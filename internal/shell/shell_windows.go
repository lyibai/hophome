package shell

import (
	"fmt"
	"os"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type conTTY struct {
	pc      windows.Handle
	in, out *os.File
	proc    windows.Handle
	once    sync.Once
}

func (t *conTTY) Read(b []byte) (int, error)  { return t.out.Read(b) }
func (t *conTTY) Write(b []byte) (int, error) { return t.in.Write(b) }
func (t *conTTY) Resize(c, r int) {
	windows.ResizePseudoConsole(t.pc, windows.Coord{X: int16(c), Y: int16(r)})
}
func (t *conTTY) Close() error {
	t.once.Do(func() {
		windows.TerminateProcess(t.proc, 0)
		windows.ClosePseudoConsole(t.pc)
		t.in.Close()
		t.out.Close()
		windows.CloseHandle(t.proc)
	})
	return nil
}

func open(cols, rows int) (TTY, error) {
	var ir, iw, or, ow windows.Handle
	if err := windows.CreatePipe(&ir, &iw, nil, 0); err != nil {
		return nil, err
	}
	if err := windows.CreatePipe(&or, &ow, nil, 0); err != nil {
		return nil, err
	}
	var pc windows.Handle
	if err := windows.CreatePseudoConsole(windows.Coord{X: int16(cols), Y: int16(rows)}, ir, ow, 0, &pc); err != nil {
		return nil, fmt.Errorf("系统不支持终端（需要 Windows 10 1809 及以上）：%w", err)
	}
	windows.CloseHandle(ir)
	windows.CloseHandle(ow)
	al, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, err
	}
	defer al.Delete()
	if err = al.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&pc)), unsafe.Sizeof(pc)); err != nil {
		return nil, err
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: al.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES
	cl, _ := windows.UTF16PtrFromString("powershell.exe -NoLogo")
	home, _ := os.UserHomeDir()
	dir, _ := windows.UTF16PtrFromString(home)
	var pi windows.ProcessInformation
	if err = windows.CreateProcess(nil, cl, nil, nil, false, windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT, nil, dir, &si.StartupInfo, &pi); err != nil {
		windows.ClosePseudoConsole(pc)
		return nil, err
	}
	windows.CloseHandle(pi.Thread)
	t := &conTTY{pc: pc, in: os.NewFile(uintptr(iw), "in"), out: os.NewFile(uintptr(or), "out"), proc: pi.Process}
	go func() {
		windows.WaitForSingleObject(pi.Process, windows.INFINITE)
		time.Sleep(200 * time.Millisecond)
		t.Close()
	}()
	return t, nil
}
