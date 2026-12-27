package desk

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/lyibai/hophome/internal/platform"
)

func xclip(in string, args ...string) (string, bool) {
	p, err := exec.LookPath("xclip")
	if err != nil || os.Getenv("DISPLAY") == "" {
		return "", false
	}
	ctx, c := context.WithTimeout(context.Background(), time.Second)
	defer c()
	x := exec.CommandContext(ctx, p, args...)
	if in != "" {
		x.Stdin = strings.NewReader(in)
		return "", x.Run() == nil
	}
	b, err := x.Output()
	return string(b), err == nil
}

func getClipboard() string {
	if s, ok := platform.ClipText(); ok {
		return s
	}
	s, _ := xclip("", "-o", "-selection", "clipboard")
	return s
}

func setClipboard(s string) {
	if !platform.SetClipText(s) {
		xclip(s, "-i", "-selection", "clipboard")
	}
}

func getClipboardImage() []byte {
	if b, ok := platform.ClipPNG(); ok {
		return b
	}
	s, _ := xclip("", "-o", "-selection", "clipboard", "-t", "image/png")
	return []byte(s)
}

// useDesktopEnv 以 root 服务运行时，从已登录图形会话的进程环境里取得 DISPLAY 与授权文件
func useDesktopEnv() {
	if os.Getuid() != 0 {
		return
	}
	if d := os.Getenv("DISPLAY"); d != "" && os.Getenv("HOP_KEEP_DISPLAY") != "" {
		return
	}
	es, _ := os.ReadDir("/proc")
	for _, e := range es {
		if n := e.Name(); n[0] < '0' || n[0] > '9' {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/environ")
		if err != nil {
			continue
		}
		var disp, xa, home string
		for _, kv := range strings.Split(string(b), "\x00") {
			if v, ok := strings.CutPrefix(kv, "DISPLAY="); ok {
				disp = v
			} else if v, ok := strings.CutPrefix(kv, "XAUTHORITY="); ok {
				xa = v
			} else if v, ok := strings.CutPrefix(kv, "HOME="); ok {
				home = v
			}
		}
		if disp == "" || strings.Contains(disp, "localhost") {
			continue
		}
		if xa == "" && home != "" {
			xa = home + "/.Xauthority"
		}
		if _, err := os.Stat(xa); err == nil {
			os.Setenv("XAUTHORITY", xa)
		}
		os.Setenv("DISPLAY", disp)
		return
	}
}

func watchClipboard() (func() bool, func()) {
	x, stop := platform.WatchClipboard()
	w := platform.ClipWatch()
	return func() bool {
		a := x()
		if b, ok := w(); ok {
			return b
		}
		return a
	}, stop
}

// Notify 在这台电脑上弹出提示。urgent 是要人看到并处理的，会一直留在屏幕上
func Notify(title, msg string, urgent bool) {
	u := "normal"
	if urgent {
		u = "critical"
	}
	exec.Command("notify-send", "-u", u, title, msg).Run()
}

func shut() bool { return false }
