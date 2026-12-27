//go:build cgo && (linux || windows || darwin)

// Package platform 屏幕采集与输入注入（C 实现见 plat_linux.c / plat_windows.c）
package platform

/*
#cgo linux LDFLAGS: -ldl -lX11 -lXext -lXtst -lXfixes -lXdamage -lXrandr
#cgo windows LDFLAGS: -ld3d11 -ldxgi -lgdi32 -luser32 -lole32 -loleaut32 -luuid
#cgo darwin LDFLAGS: -framework CoreFoundation -framework CoreGraphics -framework CoreMedia -framework CoreVideo -framework IOSurface -framework AppKit -framework Foundation -framework ScreenCaptureKit -lobjc
#include "plat.h"
#include <stdlib.h>
*/
import "C"

import (
	"errors"
	"sync"
	"unsafe"
)

type Display struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

func Displays() []Display {
	if Wayland() {
		return wlDisplays()
	}
	var b [64]C.int
	n := int(C.or_displays(&b[0], 16))
	r := make([]Display, 0, n)
	for i := 0; i < n; i++ {
		r = append(r, Display{int(b[i*4]), int(b[i*4+1]), int(b[i*4+2]), int(b[i*4+3])})
	}
	return r
}

var noCapture = func() error { return errors.New("无法采集屏幕（没有图形桌面或权限不足）") }

type Capture struct {
	c          *C.or_cap
	X, Y, W, H int
	Kind       string
	wl         wlFrames // Wayland 走另一条路
}

func OpenCapture(i int) (*Capture, error) {
	if Wayland() {
		return wlOpen(i)
	}
	c := C.or_cap_open(C.int(i))
	if c == nil {
		return nil, noCapture()
	}
	var x, y, w, h C.int
	C.or_cap_size(c, &x, &y, &w, &h)
	return &Capture{c: c, X: int(x), Y: int(y), W: int(w), H: int(h), Kind: C.GoString(C.or_cap_kind(c))}, nil
}

// Next 返回 1=新画面 0=超时 -1=需重开
func (c *Capture) Next(ms int) (int, unsafe.Pointer, int) {
	if c.wl != nil {
		return c.wl.next(ms)
	}
	var p *C.uint8_t
	var st C.int
	r := C.or_cap_next(c.c, C.int(ms), &p, &st)
	return int(r), unsafe.Pointer(p), int(st)
}

type Cursor struct {
	X, Y, HX, HY, W, H int
	Visible            bool
	ID                 uint64
	RGBA               []byte // 仅形状变化时非空
}

func (c *Capture) Cursor() Cursor {
	if c.wl != nil {
		return c.wl.cursor()
	}
	var o C.or_cursor
	ch := C.or_cap_cursor(c.c, &o)
	return toCursor(&o, ch != 0)
}

func toCursor(o *C.or_cursor, changed bool) Cursor {
	r := Cursor{X: int(o.x), Y: int(o.y), HX: int(o.hx), HY: int(o.hy), W: int(o.w), H: int(o.h), Visible: o.visible != 0, ID: uint64(o.id)}
	if changed && o.rgba != nil {
		r.RGBA = C.GoBytes(unsafe.Pointer(o.rgba), o.w*o.h*4)
	}
	return r
}
func (c *Capture) Close() {
	if c.wl != nil {
		c.wl.close()
		return
	}
	C.or_cap_close(c.c)
	c.c = nil
}

// Modes 可选分辨率
func Modes(disp int) [][2]int {
	var b [128]C.int
	n := int(C.or_modes(C.int(disp), &b[0], 64))
	r := make([][2]int, 0, n)
	for i := 0; i < n; i++ {
		r = append(r, [2]int{int(b[i*2]), int(b[i*2+1])})
	}
	return r
}
func SetMode(disp, w, h int) bool { return C.or_set_mode(C.int(disp), C.int(w), C.int(h)) != 0 }

// Fit 让远程屏幕正好是这个大小；做不到就选现成分辨率里最接近的
func Fit(disp, w, h int) bool {
	if C.or_fit(C.int(disp), C.int(w), C.int(h)) != 0 {
		return true
	}
	if m := Nearest(Modes(disp), w, h); m[0] > 0 {
		return SetMode(disp, m[0], m[1])
	}
	return false
}
func Privacy(on bool) bool    { return C.or_privacy(cb(on)) != 0 }
func BlockInput(on bool) bool { return C.or_block_input(cb(on)) != 0 }

// Pen 在屏幕最上层画一段标注线，不影响鼠标点击
func Pen(x0, y0, x1, y1, rgb, w int) {
	penMu.Lock()
	defer penMu.Unlock()
	C.or_pen(C.int(x0), C.int(y0), C.int(x1), C.int(y1), C.uint32_t(rgb), C.int(w))
}
func PenClear() {
	penMu.Lock()
	defer penMu.Unlock()
	C.or_pen_clear()
}

var penMu sync.Mutex

func InputSync() { C.or_input_sync() }

// TextFocus 键盘焦点是不是在能打字的地方：1 是，0 不是，-1 不知道
func TextFocus() int { return int(C.or_text_focus()) }

// FocusPID 正在接收键盘输入的窗口属于哪个进程，0 为未知
func FocusPID() int { return int(C.or_focus_pid()) }
func MouseMove(x, y int) {
	if Wayland() {
		if s := live(); s != nil {
			s.move(x, y)
		}
		return
	}
	C.or_mouse_move(C.int(x), C.int(y))
}
func MouseButton(b int, down bool) {
	if Wayland() {
		if s := live(); s != nil {
			s.button(b, down)
		}
		return
	}
	C.or_mouse_button(C.int(b), cb(down))
}

// TouchOpen 准备注入真正的手指触摸；做不到返回 false
func TouchOpen() bool { return C.or_touch_open() != 0 }

// Touch 一帧触摸，每个手指：编号、阶段（0 按下 1 移动 2 抬起 3 取消）、坐标
func Touch(p [][4]int) bool {
	var b [40]C.int
	n := min(len(p), 10)
	for i, v := range p[:n] {
		for j, x := range v {
			b[i*4+j] = C.int(x)
		}
	}
	return C.or_touch(&b[0], C.int(n)) != 0
}
func TouchClose() { C.or_touch_close() }
func Wheel(dx, dy int) {
	if Wayland() {
		if s := live(); s != nil {
			s.wheel(dx, dy)
		}
		return
	}
	C.or_wheel(C.int(dx), C.int(dy))
}
func Text(t string) {
	if Wayland() {
		if s := live(); s != nil {
			s.text(t)
		}
		return
	}
	for _, r := range t {
		C.or_text(C.uint32_t(r))
	}
}
func Key(code string, down bool) bool {
	k := keycode(code)
	if k == 0 {
		return false
	}
	if Wayland() {
		if s := live(); s != nil {
			s.key(k, down)
		}
		return true
	}
	C.or_key(C.int(k), cb(down))
	return true
}
func cb(b bool) C.int {
	if b {
		return 1
	}
	return 0
}
