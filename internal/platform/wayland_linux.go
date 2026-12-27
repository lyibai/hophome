//go:build cgo

package platform

// #cgo linux CFLAGS: -I/usr/include/pipewire-0.3 -I/usr/include/spa-0.2 -D_REENTRANT
// #include "wayland.h"
import "C"

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/godbus/dbus/v5"
)

/* Wayland 不让程序自己看屏幕、动键鼠，要通过桌面的授权窗口（XDG Desktop Portal）。
   用户同意后得到一张票，存在 StateDir 里，下次凭票直接接通，不再弹窗。
   画面走 PipeWire，键鼠和剪贴板走 D-Bus。 */

const (
	portal   = "org.freedesktop.portal."
	remote   = portal + "RemoteDesktop"
	cast     = portal + "ScreenCast"
	clipb    = portal + "Clipboard"
	desktop  = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	textMIME = "text/plain;charset=utf-8"
)

// StateDir 存授权票的目录，由主程序设置
var StateDir string

var (
	errWait    = errors.New("请在这台电脑的屏幕上同意远程，选好屏幕，并打开「允许远程交互」")
	errLook    = errors.New("刚才没有打开「允许远程交互」，所以还不能远程。请重新同意一次，并打开它")
	errRefused = errors.New("这台电脑上的人没有同意远程")
	errOther   = errors.New("系统的授权窗口没有打开，请再试一次")
	errStopped = errors.New("这台电脑上的人停止了远程")
	errPortal  = errors.New("这个 Wayland 桌面不支持远程操作。请改用 GNOME、KDE、Sway 或 Hyprland，或在登录界面改选 X11（Xorg）")
	errPipe    = errors.New("没有找到 PipeWire，取不到 Wayland 的画面")
)

// Wayland 现在的桌面是不是 Wayland
func Wayland() bool {
	if t := os.Getenv("XDG_SESSION_TYPE"); t == "x11" {
		return false
	} else if t == "wayland" {
		return true
	}
	return os.Getenv("WAYLAND_DISPLAY") != ""
}

type wlStream struct {
	node         uint32
	x, y, lw, lh int // 桌面自己的坐标和大小，和画面的像素数可能不同
	w, h         int // 画面的像素数，取到第一帧才知道
	off          int // 几块屏横着排开，这一块从哪里开始
}

type wlSession struct {
	bus     *dbus.Conn
	path    dbus.ObjectPath
	streams []wlStream
	clip    bool
	dc      *wlrSession // 授权窗口不管剪贴板时，另外接一条
	gone    atomic.Bool

	mu    sync.Mutex
	mine  string   // 我们放进剪贴板的文字
	mimes []string // 剪贴板里现在有哪些格式
	seq   int      // 剪贴板变过几次
	own   bool     // 现在剪贴板里的是不是我们放的
	given chan struct{}
	ax    [2]int // 没凑满一格的滚轮
}

// wlDesk 正在用的那条路：授权窗口，或 Sway 这类桌面直接给的接口
type wlDesk interface {
	wlInput
	dead() bool
	close()
	displays() []Display
	open(i int) (*Capture, error)
	canClip() bool
	clipText() string
	clipPNG() []byte
	setClip(string) bool
	clips() int
}

// direct 这个桌面能不能不经过授权窗口。问一次就够
var direct = sync.OnceValue(func() bool {
	s, err := openWLR()
	if err == nil {
		s.close()
	}
	return err == nil
})

// wl 全进程共用一次授权：两个人同时远程时，票只有一张
var wl struct {
	sync.Mutex
	users   int
	s       wlDesk
	opening bool
	stop    context.CancelFunc
	err     error
	until   time.Time // 被拒绝后过一会儿才能再问，免得一直弹窗
}

// Begin 有人开始远程；End 结束。没人远程时就关掉，桌面上的「正在共享」也随着消失
func Begin() {
	wl.Lock()
	wl.users++
	wl.Unlock()
}

func End() {
	wl.Lock()
	defer wl.Unlock()
	if wl.users--; wl.users > 0 {
		return
	}
	wl.err = nil
	if wl.stop != nil {
		wl.stop()
	}
	if wl.s != nil && (wl.s.dead() || Permitted()) { // 桌面不给票时留着，否则每次都要有人在电脑前同意
		wl.s.close()
		wl.s = nil
	}
}

func ticketFile() string { return filepath.Join(StateDir, "wayland.ticket") }

// Permitted 有没有存着授权票
func Permitted() bool {
	if direct() {
		return true
	}
	b, _ := os.ReadFile(ticketFile())
	return StateDir != "" && len(b) > 0
}

// Permit 在有人在电脑前的时候先把授权办好。ctx 结束就收起窗口
func Permit(ctx context.Context, tell func(error)) error {
	if Permitted() {
		return nil
	}
	Begin()
	defer End()
	n := 0
	for {
		_, err := session()
		if err == errLook && n < 3 { // 说清楚漏了什么，再问一次
			n++
			tell(err)
			wl.Lock()
			wl.err = nil
			wl.Unlock()
			continue
		}
		if err != errWait {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// session 正在用的授权。还没有时去要一张，这期间返回 errWait
func session() (wlDesk, error) {
	wl.Lock()
	defer wl.Unlock()
	if s := wl.s; s != nil {
		if !s.dead() {
			return s, nil
		}
		s.close()
		if wl.s = nil; !direct() {
			wl.err = errStopped // 有人点了停止，这次远程就不再自己接回来
		}
	}
	if wl.err != nil {
		return nil, wl.err
	}
	if direct() {
		s, err := openWLR()
		if err != nil {
			return nil, err
		}
		wl.s = s
		return s, nil
	}
	if wl.opening {
		return nil, errWait
	}
	if d := time.Until(wl.until); d > 0 {
		return nil, errRefused
	}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Minute)
	wl.opening, wl.stop = true, stop
	done := make(chan struct{})
	go func() {
		s, err := openPortal(ctx)
		for i := 0; i < 3 && err == errOther && ctx.Err() == nil; i++ {
			time.Sleep(time.Second)
			s, err = openPortal(ctx)
		}
		stop()
		wl.Lock()
		defer wl.Unlock()
		defer close(done)
		wl.opening, wl.stop = false, nil
		switch {
		case err == nil && wl.users > 0:
			wl.s = s
		case err == nil:
			s.close()
		case ctx.Err() == nil || wl.users > 0:
			if wl.err = err; err == errRefused {
				wl.until = time.Now().Add(30 * time.Second)
			}
		}
	}()
	wl.Unlock()
	select { // 有票时很快就好，不用先报一次「请同意」
	case <-done:
	case <-time.After(3 * time.Second):
	}
	wl.Lock()
	if wl.s != nil {
		return wl.s, nil
	}
	if wl.err != nil {
		return nil, wl.err
	}
	return nil, errWait
}

func word() string {
	b := make([]byte, 8)
	rand.Read(b)
	return "hophome" + hex.EncodeToString(b)
}

func version(b *dbus.Conn, iface string) uint32 {
	v, err := b.Object(portal+"Desktop", desktop).GetProperty(iface + ".version")
	if err != nil {
		return 0
	}
	n, _ := v.Value().(uint32)
	return n
}

// PortalOK 这个 Wayland 桌面能不能远程操作
func PortalOK() error {
	if direct() {
		return nil
	}
	b, err := dbus.ConnectSessionBus()
	if err != nil {
		return errPortal
	}
	defer b.Close()
	if version(b, remote) == 0 || version(b, cast) == 0 {
		return errPortal
	}
	if C.or_pw_ok() == 0 {
		return errPipe
	}
	return nil
}

// ask 发一个请求，等到用户或桌面的答复
func ask(ctx context.Context, b *dbus.Conn, sig chan *dbus.Signal, method string, opt map[string]dbus.Variant, args ...any) (map[string]dbus.Variant, error) {
	t := word()
	opt["handle_token"] = dbus.MakeVariant(t)
	me := strings.ReplaceAll(strings.TrimPrefix(b.Names()[0], ":"), ".", "_")
	want := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" + me + "/" + t)
	var got dbus.ObjectPath
	if err := b.Object(portal+"Desktop", desktop).CallWithContext(ctx, method, 0, append(args, opt)...).Store(&got); err != nil {
		return nil, err
	}
	for {
		select {
		case <-ctx.Done():
			b.Object(portal+"Desktop", got).Call(portal+"Request.Close", 0)
			return nil, ctx.Err()
		case s, ok := <-sig:
			if !ok {
				return nil, errPortal
			}
			if s.Name != portal+"Request.Response" || (s.Path != want && s.Path != got) || len(s.Body) != 2 {
				continue
			}
			c, _ := s.Body[0].(uint32)
			r, _ := s.Body[1].(map[string]dbus.Variant)
			if c == 2 { // 不是人拒绝的，是桌面自己没弄好，例如刚登录还没准备好
				return nil, errOther
			}
			if c != 0 {
				return nil, errRefused
			}
			return r, nil
		}
	}
}

func pair(v dbus.Variant) (int, int) {
	p, _ := v.Value().([]any)
	if len(p) != 2 {
		return 0, 0
	}
	a, _ := p[0].(int32)
	b, _ := p[1].(int32)
	return int(a), int(b)
}

func openPortal(ctx context.Context) (s *wlSession, err error) {
	if C.or_pw_ok() == 0 {
		return nil, errPipe
	}
	b, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, errPortal
	}
	s = &wlSession{bus: b, given: make(chan struct{}, 1)}
	defer func() {
		if err != nil {
			s.close()
			s = nil
		}
	}()
	rv := version(b, remote)
	if rv == 0 || version(b, cast) == 0 {
		return s, errPortal
	}
	for _, m := range []string{"Request", "Session", "Clipboard"} {
		if err = b.AddMatchSignal(dbus.WithMatchInterface(portal + m)); err != nil {
			return
		}
	}
	sig := make(chan *dbus.Signal, 64)
	b.Signal(sig)
	r, err := ask(ctx, b, sig, remote+".CreateSession", map[string]dbus.Variant{"session_handle_token": dbus.MakeVariant(word())})
	if err != nil {
		return
	}
	h, _ := r["session_handle"].Value().(string)
	if s.path = dbus.ObjectPath(h); !s.path.IsValid() {
		return s, errPortal
	}
	o := map[string]dbus.Variant{"types": dbus.MakeVariant(uint32(3))} // 键盘和鼠标
	if rv >= 2 {
		o["persist_mode"] = dbus.MakeVariant(uint32(2)) // 一直有效，直到用户在系统设置里收回
		if t, _ := os.ReadFile(ticketFile()); StateDir != "" && len(t) > 0 {
			o["restore_token"] = dbus.MakeVariant(string(t))
		}
	}
	if _, err = ask(ctx, b, sig, remote+".SelectDevices", o, s.path); err != nil {
		return
	}
	mode := uint32(2) // 光标画在画面里
	if v, e := b.Object(portal+"Desktop", desktop).GetProperty(cast + ".AvailableCursorModes"); e == nil {
		if n, _ := v.Value().(uint32); n&4 != 0 {
			mode = 4 // 光标单独送来，操作端移动时不用等画面
		}
	}
	if _, err = ask(ctx, b, sig, cast+".SelectSources", map[string]dbus.Variant{"types": dbus.MakeVariant(uint32(1)), "multiple": dbus.MakeVariant(true), "cursor_mode": dbus.MakeVariant(mode)}, s.path); err != nil {
		return
	}
	if version(b, clipb) > 0 {
		b.Object(portal+"Desktop", desktop).CallWithContext(ctx, clipb+".RequestClipboard", 0, s.path, map[string]dbus.Variant{})
	}
	if r, err = ask(ctx, b, sig, remote+".Start", map[string]dbus.Variant{}, s.path, ""); err != nil {
		return
	}
	if n, _ := r["devices"].Value().(uint32); n&3 != 3 {
		return s, errLook // 这个开关默认是关着的，很容易漏掉
	}
	if s.clip, _ = r["clipboard_enabled"].Value().(bool); !s.clip {
		if s.dc, _ = openWL(false); s.dc != nil {
			s.clip, s.dc.given = true, s.took
		}
	}
	ss, _ := r["streams"].Value().([][]any)
	for _, v := range ss {
		if len(v) != 2 {
			continue
		}
		var t wlStream
		t.node, _ = v[0].(uint32)
		p, _ := v[1].(map[string]dbus.Variant)
		t.x, t.y = pair(p["position"])
		t.lw, t.lh = pair(p["size"])
		s.streams = append(s.streams, t)
	}
	if len(s.streams) == 0 {
		return s, errRefused
	}
	slices.SortStableFunc(s.streams, func(a, b wlStream) int { return (a.x - b.x) + (a.y-b.y)*100000 })
	for i := range s.streams { // 输入时要知道点在哪一块上，所以把几块屏排成互不重叠的一行
		s.streams[i].off = i * 100000
	}
	if t, _ := r["restore_token"].Value().(string); t != "" && StateDir != "" { // 票只能用一次，每次都会换新的
		f := ticketFile()
		if os.WriteFile(f+".new", []byte(t), 0o600) == nil {
			os.Rename(f+".new", f)
		}
	} else if t == "" {
		os.Remove(ticketFile())
	}
	go s.listen(sig)
	// 桌面收到第一次操作时才造出虚拟键鼠，那一下常常会丢。先送两个没有效果的：没有定义的键、原地不动
	s.key(240, true)
	s.key(240, false)
	s.tell("NotifyPointerMotion", 0.0, 0.0)
	return s, nil
}

func (s *wlSession) call(m string, a ...any) error {
	return s.bus.Object(portal+"Desktop", desktop).Call(m, 0, append([]any{s.path}, a...)...).Err
}

// tell 送一次键鼠操作。要等回音再送下一个：桌面的授权服务会同时处理几个请求，连着送会打乱先后，把 ho 打成 oh
func (s *wlSession) tell(m string, a ...any) {
	c, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	s.bus.Object(portal+"Desktop", desktop).CallWithContext(c, remote+"."+m, 0, append([]any{s.path, map[string]dbus.Variant{}}, a...)...)
}

func (s *wlSession) close() {
	s.gone.Store(true)
	if s.path != "" {
		s.bus.Object(portal+"Desktop", s.path).Call(portal+"Session.Close", 0)
	}
	s.bus.Close()
	if s.dc != nil {
		s.dc.close()
	}
}

func (s *wlSession) listen(sig chan *dbus.Signal) {
	for m := range sig {
		if m.Name == portal+"Session.Closed" && m.Path == s.path {
			s.gone.Store(true)
			return
		}
		if len(m.Body) == 0 {
			continue
		}
		if p, _ := m.Body[0].(dbus.ObjectPath); p != s.path {
			continue
		}
		switch m.Name {
		case clipb + ".SelectionOwnerChanged":
			o, _ := m.Body[1].(map[string]dbus.Variant)
			own, _ := o["session_is_owner"].Value().(bool)
			ms, _ := o["mime_types"].Value().([]string)
			if v, ok := o["mime_types"].Value().([]any); ok && len(v) == 1 { // 有的桌面多包了一层
				ms, _ = v[0].([]string)
			}
			s.mu.Lock()
			if s.mimes, s.own = ms, own; !own {
				s.seq++
			}
			s.mu.Unlock()
		case clipb + ".SelectionTransfer":
			if len(m.Body) == 3 {
				n, _ := m.Body[2].(uint32)
				go s.give(n)
			}
		}
	}
	s.gone.Store(true) // 桌面退出了
}

/* ---- 剪贴板 ---- */

// give 有程序要粘贴我们放进去的文字
func (s *wlSession) give(serial uint32) {
	var fd dbus.UnixFD
	err := s.bus.Object(portal+"Desktop", desktop).Call(clipb+".SelectionWrite", 0, s.path, serial).Store(&fd)
	if err == nil {
		f := os.NewFile(uintptr(fd), "clip")
		s.mu.Lock()
		t := s.mine
		s.mu.Unlock()
		_, err = io.WriteString(f, t)
		f.Close()
	}
	s.call(clipb+".SelectionWriteDone", serial, err == nil)
	s.took()
}

func (s *wlSession) took() {
	select {
	case s.given <- struct{}{}:
	default:
	}
}

func (s *wlSession) read(mime string, limit int64) []byte {
	var fd dbus.UnixFD
	if s.bus.Object(portal+"Desktop", desktop).Call(clipb+".SelectionRead", 0, s.path, mime).Store(&fd) != nil {
		return nil
	}
	syscall.SetNonblock(int(fd), true) // 这样才能限时
	f := os.NewFile(uintptr(fd), "clip")
	defer f.Close()
	f.SetReadDeadline(time.Now().Add(2 * time.Second)) // 复制的那个程序可能一直不给
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil
	}
	return b
}

// clipSession 能用桌面剪贴板接口的会话；没有就让调用方改用 xclip
func clipSession() wlDesk {
	if !Wayland() {
		return nil
	}
	wl.Lock()
	defer wl.Unlock()
	if wl.s == nil || !wl.s.canClip() {
		return nil
	}
	return wl.s
}

// ClipText 读剪贴板里的文字；ok 为 false 时这条路走不通
func ClipText() (t string, ok bool) {
	s := clipSession()
	if s == nil {
		return "", false
	}
	return s.clipText(), true
}

func (s *wlSession) clipText() string {
	if s.dc != nil {
		return s.dc.clipText()
	}
	s.mu.Lock()
	ms, own, mine := s.mimes, s.own, s.mine
	s.mu.Unlock()
	if own {
		return mine
	}
	for _, m := range []string{textMIME, "UTF8_STRING", "text/plain"} {
		if slices.Contains(ms, m) {
			return string(s.read(m, 1<<20))
		}
	}
	return ""
}

func ClipPNG() ([]byte, bool) {
	s := clipSession()
	if s == nil {
		return nil, false
	}
	return s.clipPNG(), true
}

func (s *wlSession) canClip() bool { return s.clip && !s.dead() }

func (s *wlSession) clipPNG() []byte {
	if s.dc != nil {
		return s.dc.clipPNG()
	}
	s.mu.Lock()
	has := slices.Contains(s.mimes, "image/png")
	s.mu.Unlock()
	if !has {
		return nil
	}
	return s.read("image/png", 8<<20)
}

func SetClipText(t string) bool {
	s := clipSession()
	return s != nil && s.setClip(t)
}

func (s *wlSession) setClip(t string) bool {
	if s.dc != nil {
		return s.dc.setClip(t)
	}
	s.mu.Lock()
	s.mine = t
	s.mu.Unlock()
	return s.call(clipb+".SetSelection", map[string]dbus.Variant{"mime_types": dbus.MakeVariant([]string{textMIME, "text/plain", "UTF8_STRING", "STRING", "TEXT"})}) == nil
}

// ClipWatch 返回「剪贴板变过没有」。授权可能中途才拿到，或换成新的，刚接上时已有的内容不算变化
func ClipWatch() func() (changed, ok bool) {
	var was wlDesk
	n := 0
	return func() (bool, bool) {
		s := clipSession()
		if s == nil {
			return false, false
		}
		v := s.clips()
		ch := s == was && v != n
		was, n = s, v
		return ch, true
	}
}

func (s *wlSession) clips() int {
	if s.dc != nil {
		return s.dc.clips()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seq
}

/* ---- 画面 ---- */

type wlCap struct {
	p *C.or_pw
	s *wlSession
	i int
}

func wlDisplays() (r []Display) {
	wl.Lock()
	defer wl.Unlock()
	if wl.s != nil {
		return wl.s.displays()
	}
	return
}

func (s *wlSession) displays() (r []Display) {
	for _, t := range s.streams {
		r = append(r, Display{t.x, t.y, t.lw, t.lh})
	}
	return
}

func (s *wlSession) dead() bool { return s.gone.Load() }

func wlOpen(i int) (*Capture, error) {
	s, err := session()
	if err != nil {
		return nil, err
	}
	return s.open(i)
}

func (s *wlSession) open(i int) (*Capture, error) {
	if i < 0 || i >= len(s.streams) {
		i = 0
	}
	var fd dbus.UnixFD
	if err := s.bus.Object(portal+"Desktop", desktop).Call(cast+".OpenPipeWireRemote", 0, s.path, map[string]dbus.Variant{}).Store(&fd); err != nil {
		return nil, noCapture()
	}
	t := &s.streams[i]
	p := C.or_pw_open(C.int(fd), C.uint32_t(t.node))
	if p == nil {
		return nil, noCapture()
	}
	var w, h C.int
	if C.or_pw_wait(p, 5000, &w, &h) <= 0 {
		C.or_pw_close(p)
		return nil, noCapture()
	}
	wl.Lock()
	t.w, t.h = int(w), int(h)
	if t.lw <= 0 || t.lh <= 0 {
		t.lw, t.lh = t.w, t.h
	}
	wl.Unlock()
	return &Capture{wl: &wlCap{p: p, s: s, i: i}, X: t.off, W: int(w), H: int(h), Kind: "wayland"}, nil
}

func (c *wlCap) next(ms int) (int, unsafe.Pointer, int) {
	if c.s.dead() {
		return -1, nil, 0
	}
	var o *C.uint8_t
	var st C.int
	r := C.or_pw_next(c.p, C.int(ms), &o, &st)
	return int(r), unsafe.Pointer(o), int(st)
}

func (c *wlCap) cursor() Cursor {
	var o C.or_cursor
	ch := C.or_pw_cursor(c.p, &o)
	return toCursor(&o, ch != 0)
}

func (c *wlCap) close() { C.or_pw_close(c.p) }

/* ---- 键鼠 ---- */

// live 正在用的授权。没有画面就不该有操作，所以不会为了操作去弹窗
func live() wlInput {
	wl.Lock()
	defer wl.Unlock()
	if wl.s == nil || wl.s.dead() {
		return nil
	}
	return wl.s
}

func (s *wlSession) move(x, y int) {
	i := x / 100000
	if x < 0 || i >= len(s.streams) {
		return
	}
	wl.Lock()
	t := s.streams[i]
	wl.Unlock()
	if t.w > 0 && t.h > 0 { // 画面的像素换成桌面的坐标，屏幕有缩放时两者不同
		s.tell("NotifyPointerMotionAbsolute", t.node, float64(x-t.off)*float64(t.lw)/float64(t.w), float64(y)*float64(t.lh)/float64(t.h))
	}
}

func state(down bool) uint32 {
	if down {
		return 1
	}
	return 0
}

var buttons = [...]int32{0x110, 0x112, 0x111, 0x113, 0x114}

func (s *wlSession) button(b int, down bool) {
	if b >= 0 && b < len(buttons) {
		s.tell("NotifyPointerButton", buttons[b], state(down))
	}
}

func (s *wlSession) wheel(dx, dy int) {
	notches(&s.ax, dx, dy, func(i, n int) { s.tell("NotifyPointerAxisDiscrete", uint32(i), int32(n)) })
}

// notches 把细碎的滚动凑成一格一格的
func notches(ax *[2]int, dx, dy int, f func(axis, n int)) {
	for i, d := range []int{dy, dx} { // 0 竖 1 横；传来的向上为正
		if i == 0 {
			d = -d
		}
		ax[i] += d
		if n := ax[i] / 120; n != 0 {
			ax[i] -= n * 120
			f(i, n)
		} else if ax[i] >= 60 || ax[i] <= -60 {
			n := 1
			if ax[i] < 0 {
				n = -1
			}
			ax[i] -= n * 120
			f(i, n)
		}
	}
}

func (s *wlSession) key(code int, down bool) {
	s.tell("NotifyKeyboardKeycode", int32(code), state(down))
}

// paste 当前键盘布局上没有的字（中文、表情等）打不出来，借剪贴板粘贴，再把原来的内容放回去
func (s *wlSession) paste(t string) {
	old := s.clipText()
	select {
	case <-s.given:
	default:
	}
	if !s.setClip(t) {
		return
	}
	if s.dc != nil { // 剪贴板和键盘走的不是同一条路，等应用先知道剪贴板变了
		time.Sleep(150 * time.Millisecond)
		select {
		case <-s.given: // 桌面的剪贴板管理程序也会来取，不算
		default:
		}
	}
	for _, k := range []struct {
		c int
		d bool
	}{{42, true}, {110, true}, {110, false}, {42, false}} { // Shift+Insert：多数程序都认，终端里不会像 Ctrl+V 那样变成控制字符
		s.key(k.c, k.d)
	}
	select {
	case <-s.given:
	case <-time.After(700 * time.Millisecond):
	}
	if old != "" {
		s.setClip(old)
	}
}

func (s *wlSession) text(t string) {
	if s.clip && strings.ContainsFunc(t, func(r rune) bool { return r > 126 }) {
		s.paste(t)
		return
	}
	for _, r := range t {
		k := int32(r)
		switch {
		case r == '\n':
			k = 0xff0d
		case r == '\t':
			k = 0xff09
		case r >= 0x100:
			k = 0x01000000 | r
		}
		s.tell("NotifyKeyboardKeysym", k, uint32(1))
		s.tell("NotifyKeyboardKeysym", k, uint32(0))
	}
}
