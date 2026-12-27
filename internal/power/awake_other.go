//go:build !windows

package power

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"syscall"
)

// Awake 从现在起不自动睡眠，直到调用返回的函数。screen 为真时屏幕也不关
func Awake(screen bool) func() {
	var c *exec.Cmd
	if runtime.GOOS == "darwin" {
		f := "-i"
		if screen {
			f = "-di"
			go exec.Command("/usr/bin/caffeinate", "-u", "-t", "2").Run() // 屏幕已经关了就点亮
		}
		c = exec.Command("/usr/bin/caffeinate", f, "-w", strconv.Itoa(os.Getpid()))
	} else { // 没有 systemd 的不管
		c = exec.Command("systemd-inhibit", "--what=idle", "--who=HopHome", "--why=Remote session", "tail", "-f", "/dev/null", "--pid="+strconv.Itoa(os.Getpid()))
	}
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if c.Start() != nil {
		return func() {}
	}
	return func() { syscall.Kill(-c.Process.Pid, syscall.SIGKILL); c.Wait() }
}
