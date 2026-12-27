package desk

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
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

// lockers 各种桌面的锁屏服务。KDE 也用通用的名字，但别的桌面占着那个名字时不一定会锁
var lockers = []struct{ own, dest, path, call string }{
	{"org.gnome.ScreenSaver", "org.gnome.ScreenSaver", "/org/gnome/ScreenSaver", "org.gnome.ScreenSaver.Lock"},
	{"org.cinnamon.ScreenSaver", "org.cinnamon.ScreenSaver", "/org/cinnamon/ScreenSaver", "org.cinnamon.ScreenSaver.Lock"},
	{"org.mate.ScreenSaver", "org.mate.ScreenSaver", "/org/mate/ScreenSaver", "org.mate.ScreenSaver.Lock"},
	{"org.xfce.ScreenSaver", "org.xfce.ScreenSaver", "/org/xfce/ScreenSaver", "org.xfce.ScreenSaver.Lock"},
	{"org.kde.screensaver", "org.freedesktop.ScreenSaver", "/ScreenSaver", "org.freedesktop.ScreenSaver.Lock"},
}

// locker 找到这个桌面的锁屏服务。f 是空的时候只看有没有
func locker(f func(c *dbus.Conn, dest, path, call string) error) error {
	useDesktopEnv()
	c, err := dbus.SessionBusPrivateNoAutoStartup() // 没有就算了，不要另外启动一个
	if err != nil {
		return err
	}
	defer c.Close()
	if err = c.Auth(nil); err != nil {
		return err
	}
	if err = c.Hello(); err != nil {
		return err
	}
	ctx, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	for _, l := range lockers {
		var has bool
		if c.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, l.own).Store(&has); has {
			if f == nil {
				return nil
			}
			return f(c, l.dest, l.path, l.call)
		}
	}
	return errors.ErrUnsupported
}

// CanLock 能不能替人锁屏，锁了以后还能远程进来解锁。Wayland 桌面锁屏以后能不能操作还没确认，先不提供
func CanLock() bool { return !platform.Wayland() && locker(nil) == nil }

// Lock 锁屏
func Lock() error {
	return locker(func(c *dbus.Conn, dest, path, call string) error {
		args := []any{}
		if strings.Contains(dest, "cinnamon") { // 它要一句显示在锁屏上的话
			args = append(args, "")
		}
		ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		return c.Object(dest, dbus.ObjectPath(path)).CallWithContext(ctx, call, 0, args...).Err
	})
}
