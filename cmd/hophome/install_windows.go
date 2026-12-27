package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/lyibai/hophome/internal/host"
)

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

// detach 离开登录时弹出的黑窗口，它会随之关闭
func detach() { windows.NewLazySystemDLL("kernel32.dll").NewProc("FreeConsole").Call() }

func lockFile(p string) (func(), error) {
	n, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(n, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return func() { windows.CloseHandle(h) }, nil
}

func kill(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		p.Kill()
	}
}

func place() (string, error) {
	d := os.Getenv("LOCALAPPDATA")
	if d == "" {
		return "", errors.New("找不到当前用户的程序目录")
	}
	return filepath.Join(d, "HopHome", "hophome.exe"), nil
}

func install(st *host.Store) (string, error) {
	exe, err := place()
	if err != nil {
		return "", err
	}
	if err = halt(st); err != nil {
		return "", err
	}
	if err = copySelf(exe); err != nil {
		return "", err
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return "", err
	}
	defer k.Close()
	if err = k.SetStringValue("HopHome", `"`+exe+`" run -background`); err != nil {
		return "", err
	}
	c := exec.Command(exe, "run", "-background")
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP}
	if err = c.Start(); err != nil {
		return "", err
	}
	return exe, c.Process.Release()
}

func uninstall(st *host.Store) error {
	exe, err := place()
	if err != nil {
		return err
	}
	if k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE); err == nil {
		err = k.DeleteValue("HopHome")
		k.Close()
		if err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
	}
	if err = halt(st); err != nil {
		return err
	}
	time.Sleep(300 * time.Millisecond)
	os.Remove(exe + ".old")
	if me, _ := os.Executable(); me == exe { // 正在运行的程序删不掉自己，改个名字，留给下次安装清理
		return os.Rename(exe, exe+".old")
	}
	if err = os.Remove(exe); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
