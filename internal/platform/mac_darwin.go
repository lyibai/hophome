//go:build cgo

package platform

/*
#cgo darwin CFLAGS: -fblocks -O2
#include "plat_darwin.h"
#include <stdlib.h>
#include <libproc.h>
*/
import "C"

import (
	"errors"
	"runtime"
	"strings"
	"unsafe"
)

func init() {
	runtime.LockOSThread() // 主 goroutine 固定在主线程上，留给 Main
	noCapture = func() error {
		if Access(false)&1 == 0 {
			return errors.New("这台 Mac 还没有允许录屏。请在它的「系统设置 → 隐私与安全性 → 录屏与系统录音」里打开 HopHome")
		}
		return errors.New("无法采集屏幕（显示器可能已休眠或没有连接）")
	}
}

// Main 在另一个 goroutine 里运行 f，主线程用来跑系统的事件循环。只能由 main 调用
func Main(f func()) {
	go func() { f(); C.or_loop_stop() }()
	C.or_loop()
}

// Access 系统授权：1=录屏 2=键鼠（辅助功能）；ask 时弹出系统提示
func Access(ask bool) int { return int(C.or_mac_access(cint(ask))) }

// Locked 当前登录会话是否在锁屏
func Locked() bool { return C.or_mac_locked() != 0 }

// ProcPath 进程对应的程序文件，没有权限或已退出时为空
func ProcPath(pid int) string {
	b := (*C.char)(C.malloc(4096))
	defer C.free(unsafe.Pointer(b))
	if C.proc_pidpath(C.int(pid), unsafe.Pointer(b), 4096) <= 0 {
		return ""
	}
	return C.GoString(b)
}

// Focus 只有网关的虚拟屏幕需要
func Focus() {}
func Fill()  {}

func take(p *C.char) string {
	if p == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p)
}
func Clipboard() string { return take(C.or_pb_text()) }
func SetClipboard(s string) {
	c := C.CString(s)
	C.or_pb_set_text(c)
	C.free(unsafe.Pointer(c))
}
func ClipboardFiles() []string {
	return strings.FieldsFunc(take(C.or_pb_files()), func(r rune) bool { return r == '\n' })
}
func SetClipboardFiles(ps []string) {
	c := C.CString(strings.Join(ps, "\n"))
	C.or_pb_set_files(c)
	C.free(unsafe.Pointer(c))
}
func ClipboardImage() []byte {
	var n C.int
	p := C.or_pb_image(&n)
	if p == nil {
		return nil
	}
	defer C.free(p)
	return C.GoBytes(p, n)
}
func SetClipboardImage(b []byte) {
	if len(b) > 0 {
		C.or_pb_set_image(unsafe.Pointer(&b[0]), C.int(len(b)))
	}
}

// WatchClipboard 返回「上次问过之后剪贴板变过没有」和收尾函数
func WatchClipboard() (func() bool, func()) {
	n := C.or_pb_count()
	return func() bool { v := C.or_pb_count(); ch := v != n; n = v; return ch }, func() {}
}

// Sound 系统正在播放的声音，48 kHz 双声道
type Sound struct{ s *C.or_snd }

func OpenSound() (*Sound, error) {
	s := C.or_snd_open()
	if s == nil {
		return nil, noCapture()
	}
	return &Sound{s}, nil
}
func (s *Sound) Read(pcm []int16) bool {
	return C.or_snd_read(s.s, (*C.int16_t)(&pcm[0]), C.int(len(pcm))) != 0
}
func (s *Sound) Close() { C.or_snd_close(s.s) }

func cint(b bool) C.int {
	if b {
		return 1
	}
	return 0
}
