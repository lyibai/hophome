//go:build cgo

package platform

import (
	"encoding/binary"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

/* 直接和 Wayland 桌面说话。只用到很少几个接口，自己写比多装一个库、再用工具生成代码简单 */

type wlEvent struct {
	b  []byte
	c  *wlConn
	op uint16
}

func (e *wlEvent) u() uint32 {
	if len(e.b) < 4 {
		return 0
	}
	v := binary.NativeEndian.Uint32(e.b)
	e.b = e.b[4:]
	return v
}
func (e *wlEvent) i() int { return int(int32(e.u())) }
func (e *wlEvent) s() string {
	n := int(e.u())
	if n < 1 || n > len(e.b) {
		e.b = nil
		return ""
	}
	s := string(e.b[:n-1])
	e.b = e.b[min(len(e.b), (n+3)&^3):]
	return s
}

// fd 随这个事件送来的文件；没有时是 -1
func (e *wlEvent) fd() int {
	if len(e.c.fds) == 0 {
		return -1
	}
	f := e.c.fds[0]
	e.c.fds = e.c.fds[1:]
	return f
}

type wlFD int // 要送过去的文件，送完由调用方关

type wlConn struct {
	c    *net.UnixConn
	fds  []int // 只有读的那一方用
	mu   sync.Mutex
	next uint32
	free []uint32
	on   map[uint32]func(*wlEvent)
	err  error
	done chan struct{}
}

func wlDial() (*wlConn, error) {
	d := os.Getenv("WAYLAND_DISPLAY")
	if d == "" {
		d = "wayland-0"
	}
	if !filepath.IsAbs(d) {
		d = filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), d)
	}
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: d, Net: "unix"})
	if err != nil {
		return nil, err
	}
	w := &wlConn{c: c, next: 2, on: map[uint32]func(*wlEvent){}, done: make(chan struct{})}
	w.on[1] = func(e *wlEvent) {
		switch e.op {
		case 0:
			o, n, m := e.u(), e.u(), e.s()
			_, _ = o, n
			w.fail(errors.New("wayland: " + m))
		case 1: // 桌面不再用这个编号了
			id := e.u()
			w.mu.Lock()
			delete(w.on, id)
			w.free = append(w.free, id)
			w.mu.Unlock()
		}
	}
	go w.loop()
	return w, nil
}

func (w *wlConn) fail(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err == nil {
		w.err = err
		w.c.Close()
		close(w.done)
	}
}

func (w *wlConn) dead() bool {
	select {
	case <-w.done:
		return true
	default:
		return false
	}
}

func (w *wlConn) loop() {
	defer func() {
		for _, f := range w.fds {
			syscall.Close(f)
		}
	}()
	var buf []byte
	b, oob := make([]byte, 1<<16), make([]byte, syscall.CmsgSpace(28*4))
	for {
		n, on, _, _, err := w.c.ReadMsgUnix(b, oob)
		if err != nil || n == 0 {
			w.fail(errors.New("wayland: closed"))
			return
		}
		if ms, err := syscall.ParseSocketControlMessage(oob[:on]); err == nil {
			for _, m := range ms {
				if f, err := syscall.ParseUnixRights(&m); err == nil {
					for _, x := range f {
						syscall.CloseOnExec(x)
					}
					w.fds = append(w.fds, f...)
				}
			}
		}
		buf = append(buf, b[:n]...)
		for len(buf) >= 8 {
			id, h := binary.NativeEndian.Uint32(buf), binary.NativeEndian.Uint32(buf[4:])
			l := int(h >> 16)
			if l < 8 {
				w.fail(errors.New("wayland: bad message"))
				return
			}
			if len(buf) < l {
				break
			}
			w.mu.Lock()
			f := w.on[id]
			w.mu.Unlock()
			if f != nil {
				f(&wlEvent{b: buf[8:l:l], c: w, op: uint16(h)})
			}
			buf = buf[l:]
		}
	}
}

// add 领一个新编号。f 在读的那一方里运行，不能等别的事
func (w *wlConn) add(f func(*wlEvent)) uint32 {
	if f == nil {
		f = func(*wlEvent) {}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	var id uint32
	if n := len(w.free); n > 0 {
		id, w.free = w.free[n-1], w.free[:n-1]
	} else {
		id = w.next
		w.next++
	}
	w.on[id] = f
	return id
}

// listen 桌面自己编号的东西（复制的内容）
func (w *wlConn) listen(id uint32, f func(*wlEvent)) {
	w.mu.Lock()
	w.on[id] = f
	w.mu.Unlock()
}

func (w *wlConn) send(id uint32, op uint16, args ...any) {
	b := make([]byte, 8, 64)
	var oob []byte
	put := func(v uint32) { b = binary.NativeEndian.AppendUint32(b, v) }
	for _, a := range args {
		switch v := a.(type) {
		case uint32:
			put(v)
		case int:
			put(uint32(int32(v)))
		case float64: // 24.8 定点数
			put(uint32(int32(v * 256)))
		case string:
			put(uint32(len(v) + 1))
			b = append(append(b, v...), 0)
			for len(b)%4 != 0 {
				b = append(b, 0)
			}
		case wlFD:
			oob = append(oob, syscall.UnixRights(int(v))...)
		}
	}
	binary.NativeEndian.PutUint32(b, id)
	binary.NativeEndian.PutUint32(b[4:], uint32(len(b))<<16|uint32(op))
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err == nil {
		w.c.WriteMsgUnix(b, oob, nil)
	}
}

// sync 等桌面把前面的都处理完
func (w *wlConn) sync() error {
	ch := make(chan struct{})
	w.send(1, 0, w.add(func(*wlEvent) { close(ch) }))
	select {
	case <-ch:
		return nil
	case <-w.done:
		return w.err
	}
}

// memfd 一块可以和桌面共用的内存
func memfd(n int) (int, []byte, error) {
	f, err := unix.MemfdCreate("hophome", unix.MFD_CLOEXEC)
	if err != nil {
		return -1, nil, err
	}
	if err = unix.Ftruncate(f, int64(n)); err == nil {
		var b []byte
		if b, err = unix.Mmap(f, 0, n, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED); err == nil {
			return f, b, nil
		}
	}
	unix.Close(f)
	return -1, nil, err
}
