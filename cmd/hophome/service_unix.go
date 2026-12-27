//go:build !windows

package main

import (
	"os"
	"os/exec"
	"syscall"
)

func detach() {}

func lockFile(p string) (func(), error) {
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

func kill(pid int) { syscall.Kill(pid, syscall.SIGTERM) }

// launch 另开一个不随这个窗口关闭的进程
func launch(exe string, args ...string) error {
	c := exec.Command(exe, args...)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	c.Dir = "/"
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}
