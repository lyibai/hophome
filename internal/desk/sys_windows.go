package desk

import (
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	k32        = windows.NewLazySystemDLL("kernel32.dll")
	u32        = windows.NewLazySystemDLL("user32.dll")
	pGAlloc    = k32.NewProc("GlobalAlloc")
	pGFree     = k32.NewProc("GlobalFree")
	pGLock     = k32.NewProc("GlobalLock")
	pGUnlock   = k32.NewProc("GlobalUnlock")
	pGSize     = k32.NewProc("GlobalSize")
	pOpenClip  = u32.NewProc("OpenClipboard")
	pCloseClip = u32.NewProc("CloseClipboard")
	pEmptyClip = u32.NewProc("EmptyClipboard")
	pGetClip   = u32.NewProc("GetClipboardData")
	pSetClip   = u32.NewProc("SetClipboardData")
	pClipSeq   = u32.NewProc("GetClipboardSequenceNumber")
	pRegFmt    = u32.NewProc("RegisterClipboardFormatW")
	pSendMsg   = windows.NewLazySystemDLL("wtsapi32.dll").NewProc("WTSSendMessageW")
)

func clipboardSeq() uint32 { r, _, _ := pClipSeq.Call(); return uint32(r) }

func watchClipboard() (func() bool, func()) {
	last := clipboardSeq()
	return func() bool {
		s := clipboardSeq()
		c := s != last
		last = s
		return c
	}, func() {}
}

func openClip() bool {
	for i := 0; i < 10; i++ {
		if r, _, _ := pOpenClip.Call(0); r != 0 {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

func getClipboard() string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !openClip() {
		return ""
	}
	defer pCloseClip.Call()
	h, _, _ := pGetClip.Call(13)
	if h == 0 {
		return ""
	}
	p, _, _ := pGLock.Call(h)
	if p == 0 {
		return ""
	}
	defer pGUnlock.Call(h)
	n, _, _ := pGSize.Call(h)
	if n > 2<<20 {
		return ""
	}
	return windows.UTF16ToString(unsafe.Slice((*uint16)(ptr(p)), n/2))
}

func setClipboard(s string) {
	if len(s) > 1<<20 {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	u, err := windows.UTF16FromString(strings.ReplaceAll(s, "\x00", ""))
	if err != nil || !openClip() {
		return
	}
	defer pCloseClip.Call()
	pEmptyClip.Call()
	h, _, _ := pGAlloc.Call(2, uintptr(len(u)*2))
	if h == 0 {
		return
	}
	p, _, _ := pGLock.Call(h)
	copy(unsafe.Slice((*uint16)(ptr(p)), len(u)), u)
	pGUnlock.Call(h)
	if r, _, _ := pSetClip.Call(13, h); r == 0 {
		pGFree.Call(h)
	}
}

func pngFormat() uintptr {
	n, _ := windows.UTF16PtrFromString("PNG")
	r, _, _ := pRegFmt.Call(uintptr(unsafe.Pointer(n)))
	return r
}

// clipBytes 读取某种剪贴板格式的原始内容；调用前须已打开剪贴板
func clipBytes(f uintptr) []byte {
	h, _, _ := pGetClip.Call(f)
	if h == 0 {
		return nil
	}
	p, _, _ := pGLock.Call(h)
	if p == 0 {
		return nil
	}
	defer pGUnlock.Call(h)
	n, _, _ := pGSize.Call(h)
	if n == 0 || n > 200<<20 {
		return nil
	}
	return append([]byte(nil), unsafe.Slice((*byte)(ptr(p)), n)...)
}

func getClipboardImage() []byte {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !openClip() {
		return nil
	}
	b, d := clipBytes(pngFormat()), []byte(nil)
	if len(b) == 0 {
		d = clipBytes(8) // CF_DIB
	}
	pCloseClip.Call()
	if len(b) > 0 {
		return b
	}
	return dibToPNG(d)
}

func ptr(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }

func useDesktopEnv() {}

// Notify 在这台电脑上弹出提示，不等用户点掉
func Notify(title, msg string) {
	t, _ := windows.UTF16FromString(title)
	m, _ := windows.UTF16FromString(msg)
	var resp uint32
	pSendMsg.Call(0, uintptr(windows.WTSGetActiveConsoleSessionId()), uintptr(unsafe.Pointer(&t[0])), uintptr((len(t)-1)*2), uintptr(unsafe.Pointer(&m[0])), uintptr((len(m)-1)*2), 0x40, 10, uintptr(unsafe.Pointer(&resp)), 0)
}
