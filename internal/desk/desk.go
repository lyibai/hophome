// Package desk 远程桌面会话：采集屏幕、编码、按链路快慢调画质，以及注入键鼠和同步剪贴板。
// 它只认「收发一条完整消息」的通道，加密和走哪条线路由 link 包负责。
package desk

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"log"
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lyibai/hophome/internal/platform"
	"github.com/lyibai/hophome/internal/say"
	"github.com/lyibai/hophome/internal/wire"
)

// Conn 一条已经加密、按顺序送达的消息通道
type Conn interface {
	Send([]byte) error
	Recv(context.Context) ([]byte, error)
}

// Line 知道线路往返时间的通道
type Line interface{ RTT() time.Duration }

// Opts 被远程的电脑自己决定的权限，操作端改不了
type Opts struct {
	ViewOnly bool
	NoClip   bool
	NoSound  bool
	SAS      bool // 能代按 Ctrl+Alt+Del：只有装成 Windows 系统服务时
}

// 画质档：运动时基准 q、静止后清晰化目标 q（0 最清晰，63 最省）
var tiers = map[string][2]int{"max": {16, 0}, "sharp": {24, 6}, "balanced": {34, 12}, "saver": {48, 34}}

type sent struct {
	at    time.Time
	bytes int
}

type desktop struct {
	pasted atomic.Pointer[string] // 操作者刚送来的剪贴板文字
	conn   Conn
	ctx    context.Context
	opts   Opts

	keyed   atomic.Int64 // 上次按键（毫秒）
	mu      sync.Mutex
	flight  map[uint32]sent
	fbytes  int
	ackRTT  [2]time.Duration // 从发出一帧到对方画好，这十秒和上十秒里最短的
	rttAt   time.Time
	lastAck time.Time
	bw      float64 // 字节/秒，链路带宽估计
	wake    chan struct{}
	want    string // 期望编码
	soft    bool   // 对方用软件解码
	tier    string
	retier  bool // 刚换了画质档位
	fps     int
	disp    int
	hidden  bool
	limit   float64 // 操作者设定的带宽上限，字节/秒；0=不限
	stat    bool
	needKey bool
	reopen  bool

	ox, oy, w, h int
	pressed      map[string]bool
	btn          [5]bool
	kinds        map[uint64]bool
	mute         func() // 停掉正在传的声音
}

func (d *desktop) kick() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

func (d *desktop) send(b []byte) error { return d.conn.Send(b) }
func (d *desktop) json(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return d.send(append([]byte{wire.JSON}, b...))
}

// Keep 系统给的授权票存在哪个目录
func Keep(dir string) { platform.StateDir = dir }

// Wayland 现在是不是 Wayland 桌面；granted 是有没有拿到长期授权，err 是这个桌面为什么不能远程
func Wayland() (yes, granted bool, err error) {
	if !platform.Wayland() {
		return false, true, nil
	}
	return true, platform.Permitted(), platform.PortalOK()
}

// Permit 趁有人在电脑前，先让系统弹出授权窗口。只有 Wayland 桌面需要
func Permit(ctx context.Context) error {
	if !platform.Wayland() {
		return nil
	}
	return platform.Permit(ctx, func(err error) { log.Print(say.Err(err)); Notify("HopHome", say.Err(err), true) })
}

// Run 跑一次远程桌面，通道断开或 ctx 结束时返回
func Run(ctx context.Context, conn Conn, o Opts) {
	useDesktopEnv()
	platform.Begin()
	defer platform.End()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	d := &desktop{conn: conn, ctx: ctx, opts: o, flight: map[uint32]sent{}, wake: make(chan struct{}, 1), tier: "balanced", fps: 30, pressed: map[string]bool{}, bw: 400_000}
	hello, inq, idone := make(chan struct{}), make(chan map[string]any, 1024), make(chan struct{})
	go func() { d.inputLoop(inq); close(idone) }()
	go func() {
		defer cancel()
		defer close(inq)
		var once sync.Once
		for {
			b, err := conn.Recv(ctx)
			if err != nil {
				return
			}
			var m map[string]any
			if len(b) == 0 || b[0] != wire.JSON || json.Unmarshal(b[1:], &m) != nil {
				continue
			}
			if d.handle(m, inq) {
				once.Do(func() { close(hello) })
			}
		}
	}()
	select {
	case <-hello:
	case <-ctx.Done():
		return
	case <-time.After(20 * time.Second):
		return
	}
	if !o.NoClip && !o.ViewOnly { // 只能看的设备也拿不到这里复制的内容，里面可能有密码
		go d.clipLoop()
	}
	done := make(chan struct{})
	go func() { d.captureLoop(); close(done) }()
	<-done
	cancel()
	select { // 确保按着的键都松开了
	case <-idone:
	case <-time.After(2 * time.Second):
	}
}

// handle 处理一条控制消息；是 hello 时返回 true
func (d *desktop) handle(m map[string]any, inq chan map[string]any) bool {
	switch t := str(m["t"]); t {
	case "ack":
		d.ack(uint32(num(m["s"])))
	case "hello":
		d.mu.Lock()
		d.want, d.soft = "jpeg", m["soft"] == true
		cs, _ := m["codecs"].([]any)
	pick:
		for _, c := range cs {
			switch s := str(c); s {
			case "av1-444", "av1-420", "vp9-444", "vp9-420", "jpeg":
				d.want = s
				break pick
			}
		}
		d.setOpts(m)
		d.needKey, d.reopen = true, true
		d.mu.Unlock()
		return true
	case "set":
		d.mu.Lock()
		d.setOpts(m)
		d.mu.Unlock()
		d.kick()
	case "kf":
		d.mu.Lock()
		d.needKey = true
		d.flight, d.fbytes = map[uint32]sent{}, 0
		d.mu.Unlock()
		d.kick()
	case "vis":
		d.mu.Lock()
		d.hidden = m["on"] != true
		d.mu.Unlock()
		d.kick()
	case "display":
		d.mu.Lock()
		d.disp, d.reopen, d.needKey = clampi(int(num(m["i"])), -1, 15), true, true
		d.mu.Unlock()
		d.kick()
	case "stat":
		d.mu.Lock()
		d.stat = m["on"] == true
		d.mu.Unlock()
	case "sound":
		d.setSound(m["on"] == true)
	case "clip":
		if s := str(m["s"]); !d.opts.ViewOnly && !d.opts.NoClip && len(s) < 1<<20 {
			d.pasted.Store(&s)
			setClipboard(s)
		}
	case "mm", "mb", "wheel", "key", "text", "up":
		if !d.opts.ViewOnly {
			select {
			case inq <- m:
			default:
			}
		}
	}
	return false
}

func (d *desktop) setOpts(m map[string]any) {
	if s := str(m["tier"]); tiers[s] != [2]int{} {
		if s != d.tier { // 整屏按新画质重发一遍，否则静止的画面看不出变化
			d.tier, d.retier, d.needKey = s, true, true
		}
	}
	if f := int(num(m["fps"])); f >= 5 && f <= 60 {
		d.fps = f
	}
	if v, ok := m["kbps"].(float64); ok {
		d.limit = math.Max(0, v) * 125
	}
}

/* ---------------- 输入 ---------------- */

func (d *desktop) inputLoop(q chan map[string]any) {
	runtime.LockOSThread() // 不解锁：线程的桌面归属可能已改变，退出时随 goroutine 销毁
	var lastSync time.Time
	for m := range q {
		if time.Since(lastSync) > 200*time.Millisecond {
			platform.InputSync()
			lastSync = time.Now()
		}
		switch t := str(m["t"]); t {
		case "mm":
			d.move(m)
		case "mb":
			d.move(m)
			if b := int(num(m["b"])); b >= 0 && b < 5 {
				d.btn[b] = m["d"] == true
				platform.MouseButton(b, d.btn[b])
			}
		case "wheel":
			platform.Wheel(clampi(int(num(m["x"])), -2400, 2400), clampi(int(num(m["y"])), -2400, 2400))
		case "key":
			d.keyed.Store(time.Now().UnixMilli())
			c, dn := str(m["c"]), m["d"] == true
			if platform.Key(c, dn) {
				if dn {
					d.pressed[c] = true
				} else {
					delete(d.pressed, c)
				}
			}
		case "text":
			d.keyed.Store(time.Now().UnixMilli())
			if s := str(m["s"]); len(s) < 20000 {
				platform.Text(s)
			}
		case "up":
			d.releaseAll()
		}
		d.kick()
	}
	platform.InputSync()
	d.releaseAll()
}

func (d *desktop) move(m map[string]any) {
	if _, ok := m["x"]; !ok {
		return
	}
	d.mu.Lock()
	ox, oy, w, h := d.ox, d.oy, d.w, d.h
	d.mu.Unlock()
	if w > 0 {
		platform.MouseMove(ox+clampi(int(num(m["x"])), 0, w-1), oy+clampi(int(num(m["y"])), 0, h-1))
	}
}

func (d *desktop) releaseAll() {
	for c := range d.pressed {
		platform.Key(c, false)
		delete(d.pressed, c)
	}
	for i, b := range d.btn {
		if b {
			platform.MouseButton(i, false)
			d.btn[i] = false
		}
	}
}

// clipLoop 这台电脑上复制的文字、图片同步给操作者
func (d *desktop) clipLoop() {
	changed, stop := watchClipboard()
	defer stop()
	again := 0 // Mac 的程序先清空再写入，只有清空那一下算变化；刚好读到空的，要再读几次
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-time.After(600 * time.Millisecond):
		}
		if changed() {
			again = 3
		}
		if again == 0 {
			continue
		}
		again--
		if t := getClipboard(); t != "" {
			again = 0
			p := d.pasted.Swap(nil)
			if p != nil && strings.ReplaceAll(*p, "\r", "") == strings.ReplaceAll(t, "\r", "") {
				continue // 是操作者刚送来的，不用再送回去
			}
			if len(t) < 1<<20 {
				d.json(map[string]any{"t": "clip", "s": t})
			}
		} else if b := getClipboardImage(); len(b) > 0 && len(b) < 8<<20 {
			again = 0
			d.json(map[string]any{"t": "cimg", "png": base64.StdEncoding.EncodeToString(b)})
		}
	}
}

func str(v any) string  { s, _ := v.(string); return s }
func num(v any) float64 { f, _ := v.(float64); return f }
