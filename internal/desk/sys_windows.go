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
	pOpenInput = u32.NewProc("OpenInputDesktop")
	pCloseDesk = u32.NewProc("CloseDesktop")
	pMakeWin   = u32.NewProc("CreateWindowExW")
	pDropWin   = u32.NewProc("DestroyWindow")
	pLoadIcon  = u32.NewProc("LoadIconW")
	pPeek      = u32.NewProc("PeekMessageW")
	pDispatch  = u32.NewProc("DispatchMessageW")
	pTray      = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")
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

// Notify 在这台电脑上弹出提示，不等用户点掉。urgent 是要人看到并处理的，用挡在中间的窗口；
// 别的在屏幕角落里显示，不打断正在做的事
func Notify(title, msg string, urgent bool) {
	if !urgent && balloon(title, msg) {
		return
	}
	t, _ := windows.UTF16FromString(title)
	m, _ := windows.UTF16FromString(msg)
	var resp uint32
	pSendMsg.Call(0, uintptr(windows.WTSGetActiveConsoleSessionId()), uintptr(unsafe.Pointer(&t[0])), uintptr((len(t)-1)*2), uintptr(unsafe.Pointer(&m[0])), uintptr((len(m)-1)*2), 0x40, 10, uintptr(unsafe.Pointer(&resp)), 0)
}

// tray 对应 NOTIFYICONDATAW
type tray struct {
	size             uint32
	win              uintptr
	id, flags, msg   uint32
	icon             uintptr
	tip              [128]uint16
	state, stateMask uint32
	info             [256]uint16
	ver              uint32
	title            [64]uint16
	infoFlags        uint32
	guid             windows.GUID
	big              uintptr
}

// balloon 右下角的通知，显示十秒。没有人登录、没有任务栏时不成功
func balloon(title, msg string) bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	class, _ := windows.UTF16PtrFromString("STATIC")
	const messageOnly = ^uintptr(2) // HWND_MESSAGE
	win, _, _ := pMakeWin.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, messageOnly, 0, 0, 0)
	if win == 0 {
		return false
	}
	defer pDropWin.Call(win)
	icon, _, _ := pLoadIcon.Call(0, 32516) // 系统自带的「信息」图标
	t := tray{win: win, id: 1, flags: 2 | 4 | 0x10, icon: icon, infoFlags: 1}
	t.size = uint32(unsafe.Sizeof(t))
	put := func(d []uint16, s string) { // 太长就截断，最后留一个 0
		u, _ := windows.UTF16FromString(strings.ReplaceAll(s, "\x00", ""))
		copy(d[:len(d)-1], u)
	}
	put(t.tip[:], title)
	put(t.title[:], title)
	put(t.info[:], msg)
	if r, _, _ := pTray.Call(0, uintptr(unsafe.Pointer(&t))); r == 0 {
		return false
	}
	defer pTray.Call(2, uintptr(unsafe.Pointer(&t)))
	var m [64]byte // MSG
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		for {
			if r, _, _ := pPeek.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1); r == 0 {
				break
			}
			pDispatch.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
	return true
}

// shut 正在锁屏、登录界面或管理员确认窗口，而这个进程没有资格看和操作
func shut() bool {
	h, _, _ := pOpenInput.Call(0, 0, 1) // DESKTOP_READOBJECTS
	if h == 0 {
		return true
	}
	pCloseDesk.Call(h)
	return false
}

// CanLock 普通程序看不到锁屏，锁上以后就连不进来了。只有装成系统服务才提供，由服务自己说
func CanLock() bool { return false }

// Lock 锁屏。要在登录用户自己的进程里调用
func Lock() error {
	if r, _, err := u32.NewProc("LockWorkStation").Call(); r == 0 {
		return err
	}
	return nil
}
