//go:build cgo

package platform

import (
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

/* Sway、Hyprland 这类桌面没有「允许远程操作」的授权窗口，而是直接给程序几个接口：
   截屏（wlr-screencopy）、虚拟鼠标（wlr-virtual-pointer）、虚拟键盘（virtual-keyboard）、剪贴板（data-control）。
   三个必需的都有，就走这里；否则走授权窗口那条路。 */

type wlrOut struct {
	id        uint32 // wl_output
	name      uint32
	x, y      int
	lw, lh    int
	mw, mh    int
	transform int
	ptr       uint32 // 固定在这块屏幕上的虚拟鼠标；free 时不固定，位置按整个桌面算
	free      bool
	off       int
	w, h      int
}

type wlrSession struct {
	c     *wlConn
	glob  map[string][2]uint32 // 接口名：编号、版本
	outs  []*wlrOut
	ready bool // 已经列完，之后屏幕有增减就要重开

	mu    sync.Mutex
	kb    uint32 // 和这台电脑布局一样的虚拟键盘
	tk    uint32 // 打任意文字用的虚拟键盘，布局现做
	runes []rune
	held  uint32
	lock  uint32
	last  *wlrOut
	ax    [2]int

	clipM  uint32
	clipD  uint32
	clipMu sync.Mutex
	offers map[uint32][]string
	cur    uint32 // 现在剪贴板里的内容，0 是空的
	src    uint32 // 我们放进去的，还没被别人换掉
	mine   string
	seq    int
}

const (
	iCopy  = "zwlr_screencopy_manager_v1"
	iPtr   = "zwlr_virtual_pointer_manager_v1"
	iKey   = "zwp_virtual_keyboard_manager_v1"
	iPower = "zwlr_output_power_manager_v1"
	iXdg   = "zxdg_output_manager_v1"
)

func (s *wlrSession) bind(name string, most uint32, f func(*wlEvent)) uint32 {
	g, ok := s.glob[name]
	if !ok {
		return 0
	}
	id := s.c.add(f)
	s.c.send(2, 0, g[0], name, min(most, g[1]), id)
	return id
}

func openWLR() (*wlrSession, error) {
	c, err := wlDial()
	if err != nil {
		return nil, err
	}
	s := &wlrSession{c: c, glob: map[string][2]uint32{}, offers: map[uint32][]string{}, lock: 16}
	var outs [][2]uint32
	reg := c.add(func(e *wlEvent) { // 第一个领的编号一定是 2
		switch e.op {
		case 0:
			n, i, v := e.u(), e.s(), e.u()
			if i == "wl_output" {
				if s.ready {
					c.fail(errStopped)
				}
				outs = append(outs, [2]uint32{n, v})
			} else if _, ok := s.glob[i]; !ok {
				s.glob[i] = [2]uint32{n, v}
			}
		case 1:
			if n := e.u(); s.ready && slices.ContainsFunc(s.outs, func(o *wlrOut) bool { return o.name == n }) {
				c.fail(errStopped)
			}
		}
	})
	c.send(1, 1, reg)
	fail := func(err error) (*wlrSession, error) { s.close(); return nil, err }
	if err := c.sync(); err != nil {
		return fail(err)
	}
	for _, i := range []string{iCopy, iPtr, iKey, "wl_shm", "wl_seat"} {
		if _, ok := s.glob[i]; !ok {
			return fail(errPortal)
		}
	}
	xdg := s.bind(iXdg, 2, nil)
	var osync sync.Mutex
	for _, g := range outs {
		o := &wlrOut{name: g[0]}
		o.id = c.add(func(e *wlEvent) {
			osync.Lock()
			defer osync.Unlock()
			switch e.op {
			case 0:
				x, y := e.i(), e.i()
				e.u()
				e.u()
				e.u()
				e.s()
				e.s()
				t := e.i()
				if s.ready && t != o.transform {
					c.fail(errStopped)
				}
				o.x, o.y, o.transform = x, y, t
			case 1:
				if e.u()&1 != 0 {
					o.mw, o.mh = e.i(), e.i()
				}
			}
		})
		c.send(2, 0, g[0], "wl_output", min(g[1], 2), o.id)
		if xdg != 0 {
			c.send(xdg, 1, c.add(func(e *wlEvent) {
				osync.Lock()
				defer osync.Unlock()
				switch e.op {
				case 0:
					o.x, o.y = e.i(), e.i()
				case 1:
					o.lw, o.lh = e.i(), e.i()
				}
			}), o.id)
		}
		s.outs = append(s.outs, o)
	}
	var caps uint32
	seat := s.bind("wl_seat", 1, func(e *wlEvent) {
		if e.op == 0 {
			caps = e.u()
		}
	})
	if err := c.sync(); err != nil {
		return fail(err)
	}
	if len(s.outs) == 0 {
		return fail(noCapture())
	}
	slices.SortStableFunc(s.outs, func(a, b *wlrOut) int { return (a.x - b.x) + (a.y-b.y)*100000 })
	pm := s.bind(iPtr, 2, nil)
	for i, o := range s.outs {
		o.off = i * 100000
		if o.lw <= 0 {
			if o.lw, o.lh = o.mw, o.mh; o.transform&1 != 0 {
				o.lw, o.lh = o.mh, o.mw
			}
		}
		o.ptr = c.add(nil)
		if o.free = o.transform != 0 || s.glob[iPtr][1] < 2; !o.free { // 固定在转过的屏幕上时，桌面会把位置也转一遍，各版本还不一样
			c.send(pm, 2, seat, o.id, o.ptr)
		} else {
			c.send(pm, 0, seat, o.ptr)
		}
	}
	s.last = s.outs[0]
	/* 虚拟键盘要自带布局：照抄这台电脑正在用的；没接键盘时用系统默认的 */
	var layout string
	if caps&2 != 0 {
		k := c.add(func(e *wlEvent) {
			if e.op == 0 {
				f, fd, n := e.u(), e.fd(), int(e.u())
				if fd < 0 {
					return
				}
				if b := make([]byte, min(n, 4<<20)); f == 1 && layout == "" {
					if m, _ := syscall.Pread(fd, b, 0); m > 0 {
						layout = strings.TrimRight(string(b[:m]), "\x00")
					}
				}
				syscall.Close(fd)
			}
		})
		c.send(seat, 1, k)
		if err := c.sync(); err != nil {
			return fail(err)
		}
	}
	if layout == "" {
		l := os.Getenv("XKB_DEFAULT_LAYOUT")
		if i := strings.IndexByte(l, ','); i >= 0 {
			l = l[:i]
		}
		if l == "" || strings.ContainsAny(l, "\"\n;{}") {
			l = "us"
		}
		layout = `xkb_keymap { xkb_keycodes { include "evdev+aliases(qwerty)" }; xkb_types { include "complete" }; xkb_compat { include "complete" }; xkb_symbols { include "pc+` + l + `+inet(evdev)" }; };`
	}
	km := s.bind(iKey, 1, nil)
	s.kb, s.tk = c.add(nil), c.add(nil)
	c.send(km, 0, seat, s.kb)
	c.send(km, 0, seat, s.tk)
	s.keymap(s.kb, layout)
	s.mods()
	if p := s.bind(iPower, 1, nil); p != 0 { // 屏幕关着的话先点亮，否则截不到
		for _, o := range s.outs {
			x := c.add(nil)
			c.send(p, 0, x, o.id)
			c.send(x, 0, uint32(1))
		}
	}
	for _, n := range []string{"ext_data_control_manager_v1", "zwlr_data_control_manager_v1"} {
		if s.clipM = s.bind(n, 1, nil); s.clipM != 0 {
			s.clipD = c.add(s.onclip)
			c.send(s.clipM, 1, s.clipD, seat)
			break
		}
	}
	if err := c.sync(); err != nil {
		return fail(err)
	}
	s.ready = true
	return s, nil
}

func (s *wlrSession) displays() (r []Display) {
	for _, o := range s.outs {
		r = append(r, Display{o.x, o.y, o.lw, o.lh})
	}
	return
}

func (s *wlrSession) dead() bool { return s.c.dead() }
func (s *wlrSession) close()     { s.c.fail(errStopped) }

/* ---- 剪贴板 ---- */

func (s *wlrSession) onclip(e *wlEvent) {
	id := e.u()
	s.clipMu.Lock()
	defer s.clipMu.Unlock()
	switch e.op {
	case 0:
		s.offers[id] = nil
		s.c.listen(id, func(e *wlEvent) {
			if e.op == 0 {
				m := e.s()
				s.clipMu.Lock()
				if len(s.offers[id]) < 64 {
					s.offers[id] = append(s.offers[id], m)
				}
				s.clipMu.Unlock()
			}
		})
	case 1:
		if s.src == 0 && s.ready {
			s.seq++
		}
		for o := range maps.Clone(s.offers) { // 旧的用不到了
			if o != id {
				delete(s.offers, o)
				s.c.send(o, 1)
			}
		}
		s.cur = id
	}
}

func (s *wlrSession) read(mime string, limit int64) []byte {
	var p [2]int
	if syscall.Pipe2(p[:], syscall.O_CLOEXEC) != nil {
		return nil
	}
	s.clipMu.Lock()
	id := s.cur
	if id != 0 {
		s.c.send(id, 0, mime, wlFD(p[1]))
	}
	s.clipMu.Unlock()
	syscall.Close(p[1])
	syscall.SetNonblock(p[0], true)
	f := os.NewFile(uintptr(p[0]), "clip")
	defer f.Close()
	if id == 0 {
		return nil
	}
	f.SetReadDeadline(time.Now().Add(2 * time.Second))
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil
	}
	return b
}

func (s *wlrSession) has(want ...string) string {
	s.clipMu.Lock()
	defer s.clipMu.Unlock()
	for _, m := range want {
		if slices.Contains(s.offers[s.cur], m) {
			return m
		}
	}
	return ""
}

func (s *wlrSession) clipText() string {
	s.clipMu.Lock()
	if s.src != 0 {
		defer s.clipMu.Unlock()
		return s.mine
	}
	s.clipMu.Unlock()
	if m := s.has(textMIME, "UTF8_STRING", "text/plain"); m != "" {
		return string(s.read(m, 1<<20))
	}
	return ""
}

func (s *wlrSession) clipPNG() []byte {
	if s.has("image/png") == "" {
		return nil
	}
	return s.read("image/png", 8<<20)
}

func (s *wlrSession) setClip(t string) bool {
	if s.clipM == 0 {
		return false
	}
	var id uint32
	id = s.c.add(func(e *wlEvent) {
		switch e.op {
		case 0:
			e.s()
			fd := e.fd()
			if fd < 0 {
				return
			}
			syscall.SetNonblock(fd, true)
			go func() {
				f := os.NewFile(uintptr(fd), "clip")
				defer f.Close()
				f.SetWriteDeadline(time.Now().Add(5 * time.Second))
				io.WriteString(f, t)
			}()
		case 1:
			s.clipMu.Lock()
			if s.src == id {
				s.src = 0
				s.seq++
			}
			s.clipMu.Unlock()
			s.c.send(id, 1)
		}
	})
	s.clipMu.Lock()
	defer s.clipMu.Unlock()
	s.src, s.mine = id, t
	s.c.send(s.clipM, 0, id)
	for _, m := range []string{textMIME, "text/plain", "UTF8_STRING", "STRING", "TEXT"} {
		s.c.send(id, 0, m)
	}
	s.c.send(s.clipD, 0, id)
	return !s.dead()
}

func (s *wlrSession) clips() int {
	s.clipMu.Lock()
	defer s.clipMu.Unlock()
	return s.seq
}

func (s *wlrSession) canClip() bool { return s.clipM != 0 && !s.dead() }

/* ---- 键鼠 ---- */

func now() uint32 { return uint32(time.Now().UnixMilli()) }

func (s *wlrSession) move(x, y int) {
	i := x / 100000
	if x < 0 || y < 0 || i >= len(s.outs) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.outs[i]
	if o.w <= 0 || o.h <= 0 {
		return
	}
	s.last = o
	x, y, w, h := min(x-o.off, o.w-1), min(y, o.h-1), o.w, o.h
	if o.free {
		x0, y0, x1, y1 := o.x, o.y, o.x+o.lw, o.y+o.lh
		for _, p := range s.outs {
			x0, y0, x1, y1 = min(x0, p.x), min(y0, p.y), max(x1, p.x+p.lw), max(y1, p.y+p.lh)
		}
		x, y, w, h = o.x-x0+x*o.lw/o.w, o.y-y0+y*o.lh/o.h, x1-x0, y1-y0
	}
	s.c.send(o.ptr, 1, now(), uint32(x), uint32(y), uint32(w), uint32(h))
	s.c.send(o.ptr, 4)
}

func (s *wlrSession) button(b int, down bool) {
	if b < 0 || b >= len(buttons) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.c.send(s.last.ptr, 2, now(), uint32(buttons[b]), state(down))
	s.c.send(s.last.ptr, 4)
}

func (s *wlrSession) wheel(dx, dy int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	notches(&s.ax, dx, dy, func(i, n int) {
		s.c.send(s.last.ptr, 5, uint32(0))
		s.c.send(s.last.ptr, 7, now(), uint32(i), float64(n)*15, n)
		s.c.send(s.last.ptr, 4)
	})
}

// 修饰键要自己告诉桌面。这几个编号在所有常见布局里都一样
var modBits = map[int]uint32{42: 1, 54: 1, 29: 4, 97: 4, 56: 8, 125: 64, 126: 64, 100: 128}
var lockBits = map[int]uint32{58: 2, 69: 16}

func (s *wlrSession) mods() { s.c.send(s.kb, 2, s.held, uint32(0), s.lock, uint32(0)) }

func (s *wlrSession) key(code int, down bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.c.send(s.kb, 1, now(), uint32(code), state(down))
	if m := modBits[code]; m != 0 {
		if s.held &^= m; down {
			s.held |= m
		}
		s.mods()
	} else if m := lockBits[code]; m != 0 && down {
		s.lock ^= m
		s.mods()
	}
}

func (s *wlrSession) keymap(kb uint32, t string) {
	fd, b, err := memfd(len(t) + 1)
	if err != nil {
		return
	}
	copy(b, t)
	unix.Munmap(b)
	s.c.send(kb, 0, uint32(1), wlFD(fd), uint32(len(t)+1))
	unix.Close(fd)
}

const textKeys = 200 // 一张布局最多放这么多个字

// text 现做一张布局，每个键就是一个要打的字，这样什么文字都能打，也不用动剪贴板
func (s *wlrSession) text(t string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rs := []rune(t)
	for len(rs) > 0 {
		n, add := 0, false
		for ; n < len(rs); n++ {
			if !slices.Contains(s.runes, rs[n]) {
				if len(s.runes) >= textKeys {
					if n > 0 {
						break
					}
					s.runes = nil
				}
				s.runes = append(s.runes, rs[n])
				add = true
			}
		}
		if add {
			var c, y strings.Builder
			for i, r := range s.runes {
				k := fmt.Sprintf("U%04X", r)
				switch r {
				case '\n':
					k = "Return"
				case '\t':
					k = "Tab"
				}
				fmt.Fprintf(&c, "<K%d> = %d;", i, i+9)
				fmt.Fprintf(&y, "key <K%d> {[%s]};", i, k)
			}
			s.keymap(s.tk, fmt.Sprintf(`xkb_keymap { xkb_keycodes { minimum = 8; maximum = 255; %s }; xkb_types { include "complete" }; xkb_compat { include "complete" }; xkb_symbols { %s }; };`, c.String(), y.String()))
			time.Sleep(20 * time.Millisecond) // 给应用一点时间换布局
		}
		for _, r := range rs[:n] {
			k := uint32(slices.Index(s.runes, r) + 1)
			s.c.send(s.tk, 1, now(), k, uint32(1))
			s.c.send(s.tk, 1, now(), k, uint32(0))
		}
		rs = rs[n:]
	}
	s.mods() // 换回平常的键盘
}

/* ---- 画面 ---- */

type wlrCap struct {
	s    *wlrSession
	o    *wlrOut
	copy uint32 // screencopy manager
	shm  uint32

	fd           int
	mem          []byte
	pool, buf    uint32
	bf           uint32 // 像素格式
	bw, bh, bst  int
	out          []byte
	w, h         int
	frame        uint32
	asked, first bool
	got          chan wlrGot
}

type wlrGot struct {
	kind         int // 1 可以取了 2 取好了 3 失败
	f            uint32
	w, h, stride int
	flip         bool
}

const (
	fARGB = 0
	fXRGB = 1
)

func fourcc(s string) uint32 {
	return uint32(s[0]) | uint32(s[1])<<8 | uint32(s[2])<<16 | uint32(s[3])<<24
}

var fmts = map[uint32]int{ // 每个像素几个字节
	fARGB: 4, fXRGB: 4, fourcc("XB24"): 4, fourcc("AB24"): 4, fourcc("RG24"): 3, fourcc("BG24"): 3,
	fourcc("XR30"): 4, fourcc("AR30"): 4, fourcc("XB30"): 4, fourcc("AB30"): 4,
}

func (s *wlrSession) open(i int) (*Capture, error) {
	if i < 0 || i >= len(s.outs) {
		i = 0
	}
	c := &wlrCap{s: s, o: s.outs[i], fd: -1, got: make(chan wlrGot, 8)}
	c.copy, c.shm = s.bind(iCopy, 3, nil), s.bind("wl_shm", 1, nil)
	for end := time.Now().Add(5 * time.Second); ; {
		r, _, _ := c.next(500)
		if r > 0 {
			break
		}
		if s.dead() || time.Now().After(end) {
			c.close()
			return nil, noCapture()
		}
		if r < 0 { // 屏幕可能刚点亮
			c.w, c.h = 0, 0
			time.Sleep(200 * time.Millisecond)
		}
	}
	s.mu.Lock()
	c.o.w, c.o.h = c.w, c.h
	s.mu.Unlock()
	c.first = true // 刚才那一帧还没交出去
	return &Capture{wl: c, X: c.o.off, W: c.w, H: c.h, Kind: "wayland"}, nil
}

// request 要下一帧。第一帧马上给，之后的等画面有变化才给
func (c *wlrCap) request() {
	var g wlrGot
	v := min(3, c.s.glob[iCopy][1])
	c.frame = c.s.c.add(func(e *wlEvent) {
		switch e.op {
		case 0:
			f, w, h, st := e.u(), e.i(), e.i(), e.i()
			if _, ok := fmts[f]; ok && g.w == 0 {
				g.f, g.w, g.h, g.stride = f, w, h, st
			}
			if v >= 3 {
				return
			}
			fallthrough
		case 6:
			g.kind = 1
			c.got <- g
		case 1:
			g.flip = e.u()&1 != 0
		case 2:
			g.kind = 2
			c.got <- g
		case 3:
			g.kind = 3
			c.got <- g
		}
	})
	c.s.c.send(c.copy, 0, c.frame, 1, c.o.id) // 光标画在画面里
	c.asked = true
}

func (c *wlrCap) next(ms int) (int, unsafe.Pointer, int) {
	if c.first {
		c.first = false
		return 1, unsafe.Pointer(&c.out[0]), c.w * 4
	}
	t := time.NewTimer(time.Duration(ms) * time.Millisecond)
	defer t.Stop()
	if !c.asked {
		c.request()
	}
	for {
		var g wlrGot
		select {
		case g = <-c.got:
		case <-t.C:
			return 0, nil, 0
		case <-c.s.c.done:
			return -1, nil, 0
		}
		switch g.kind {
		case 1:
			if !c.fit(g) {
				c.end()
				return -1, nil, 0
			}
			op := uint16(0)
			if c.w > 0 && c.s.glob[iCopy][1] >= 2 {
				op = 2
			}
			c.s.c.send(c.frame, op, c.buf)
		case 2:
			c.end()
			w, h := c.bw, c.bh
			if c.o.transform&1 != 0 {
				w, h = h, w
			}
			w, h = w&^1, h&^1 // 编码要双数
			if c.w == 0 {
				c.w, c.h = w, h
				b, err := unix.Mmap(-1, 0, max(4, w*h*4), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_ANON|unix.MAP_PRIVATE)
				if err != nil {
					return -1, nil, 0
				}
				if c.out != nil {
					unix.Munmap(c.out)
				}
				c.out = b
			}
			if w != c.w || h != c.h || w == 0 || h == 0 {
				return -1, nil, 0
			}
			upright(c.out, w, h, c.mem, c.bw, c.bh, c.bst, c.bf, c.o.transform, g.flip)
			return 1, unsafe.Pointer(&c.out[0]), w * 4
		default:
			c.end()
			return -1, nil, 0
		}
	}
}

func (c *wlrCap) end() {
	c.asked = false
	c.s.c.send(c.frame, 1)
}

// fit 准备好放画面的内存
func (c *wlrCap) fit(g wlrGot) bool {
	if g.w <= 0 || g.h <= 0 || g.w > 16384 || g.h > 16384 || g.stride < g.w*fmts[g.f] || g.stride > g.w*8+256 {
		return false
	}
	if c.buf != 0 && c.bw == g.w && c.bh == g.h && c.bst == g.stride && c.bf == g.f {
		return true
	}
	c.drop()
	var err error
	if c.fd, c.mem, err = memfd(g.stride * g.h); err != nil {
		return false
	}
	c.pool, c.buf = c.s.c.add(nil), c.s.c.add(nil)
	c.s.c.send(c.shm, 0, c.pool, wlFD(c.fd), len(c.mem))
	c.s.c.send(c.pool, 0, c.buf, 0, g.w, g.h, g.stride, g.f)
	c.bf, c.bw, c.bh, c.bst = g.f, g.w, g.h, g.stride
	return true
}

func (c *wlrCap) drop() {
	if c.buf != 0 {
		c.s.c.send(c.buf, 0)
		c.s.c.send(c.pool, 1)
		unix.Munmap(c.mem)
		unix.Close(c.fd)
		c.buf, c.pool, c.mem, c.fd = 0, 0, nil, -1
	}
}

func (c *wlrCap) cursor() Cursor { return Cursor{} }

func (c *wlrCap) close() {
	if c.asked {
		c.end()
	}
	c.s.c.sync()
	c.drop()
	if c.out != nil {
		unix.Munmap(c.out)
		c.out = nil
	}
}

// upright 换成统一的像素格式，竖放、倒放的屏幕转正
func upright(out []byte, w, h int, in []byte, iw, ih, st int, f uint32, tr int, flip bool) {
	n, turn := fmts[f], tr&3
	if tr > 4 { // 又翻又转时，先转后翻，方向是反的
		turn = (4 - turn) & 3
	}
	line := make([]byte, iw*4)
	for y := range ih {
		sy := y
		if flip {
			sy = ih - 1 - y
		}
		s := in[sy*st : sy*st+iw*n]
		switch f {
		case fARGB, fXRGB:
			copy(line, s)
		case fourcc("XB24"), fourcc("AB24"):
			for x := 0; x < len(line); x += 4 {
				line[x], line[x+1], line[x+2], line[x+3] = s[x+2], s[x+1], s[x], 255
			}
		case fourcc("RG24"), fourcc("BG24"):
			a, b := 0, 2
			if f == fourcc("BG24") {
				a, b = 2, 0
			}
			for x := range iw {
				line[x*4], line[x*4+1], line[x*4+2], line[x*4+3] = s[x*3+a], s[x*3+1], s[x*3+b], 255
			}
		default: // 每种颜色 10 位
			a, b := 0, 2
			if f == fourcc("XB30") || f == fourcc("AB30") {
				a, b = 2, 0
			}
			for x := 0; x < len(line); x += 4 {
				v := uint32(s[x]) | uint32(s[x+1])<<8 | uint32(s[x+2])<<16 | uint32(s[x+3])<<24
				line[x+a], line[x+1], line[x+b], line[x+3] = byte(v>>2), byte(v>>12), byte(v>>22), 255
			}
		}
		if tr == 0 {
			if y < h {
				copy(out[y*w*4:(y+1)*w*4], line)
			}
			continue
		}
		for x := range iw { // 画面里的 (x, y) 在转正以后的位置
			var ox, oy int
			mx := x
			if tr >= 4 { // 左右翻过
				mx = iw - 1 - x
			}
			switch turn {
			case 0:
				ox, oy = mx, y
			case 1:
				ox, oy = ih-1-y, mx
			case 2:
				ox, oy = iw-1-mx, ih-1-y
			case 3:
				ox, oy = y, iw-1-mx
			}
			if ox < w && oy < h {
				copy(out[(oy*w+ox)*4:], line[x*4:x*4+4])
			}
		}
	}
}
