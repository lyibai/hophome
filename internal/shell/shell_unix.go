//go:build !windows

package shell

import (
	"os"
	"os/exec"
	"runtime"

	"github.com/creack/pty"
)

type unixTTY struct {
	*os.File
	c *exec.Cmd
}

func (t unixTTY) Resize(c, r int) {
	pty.Setsize(t.File, &pty.Winsize{Cols: uint16(c), Rows: uint16(r)})
}
func (t unixTTY) Close() error { t.c.Process.Kill(); err := t.File.Close(); go t.c.Wait(); return err }

func open(cols, rows int) (TTY, error) {
	sh := os.Getenv("SHELL")
	if _, err := os.Stat(sh); err != nil {
		if sh = "/bin/bash"; runtime.GOOS == "darwin" {
			sh = "/bin/zsh"
		}
		if _, err := os.Stat(sh); err != nil {
			sh = "/bin/sh"
		}
	}
	c := exec.Command(sh, "-l")
	c.Env = append(os.Environ(), "TERM=xterm-256color")
	if os.Getenv("LANG") == "" && os.Getenv("LC_ALL") == "" { // 开机自动运行时可能没有，中文会变成问号
		c.Env = append(c.Env, map[bool]string{true: "LANG=en_US.UTF-8", false: "LANG=C.UTF-8"}[runtime.GOOS == "darwin"])
	}
	c.Dir, _ = os.UserHomeDir()
	f, err := pty.StartWithSize(c, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	return unixTTY{f, c}, nil
}
