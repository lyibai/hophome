package power

import (
	"runtime"

	"golang.org/x/sys/windows"
)

var pState = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")

// Awake 从现在起不自动睡眠，直到调用返回的函数。screen 为真时屏幕也不关
func Awake(screen bool) func() {
	quit, done := make(chan struct{}), make(chan struct{})
	go func() { // 这个状态跟着线程走
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(done)
		const continuous = 0x80000000
		f := uintptr(continuous | 1)
		if screen {
			f |= 2
		}
		pState.Call(f)
		<-quit
		pState.Call(continuous)
	}()
	return func() { close(quit); <-done }
}
