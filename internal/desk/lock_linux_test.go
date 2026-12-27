package desk

import (
	"bufio"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
)

type fakeLocker struct{ locked chan bool }

func (s fakeLocker) Lock() *dbus.Error { s.locked <- true; return nil }

func TestLockScreen(t *testing.T) { // 在单独的总线上放一个假的锁屏服务
	p, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("没有 dbus-daemon")
	}
	c := exec.Command(p, "--session", "--nofork", "--print-address")
	o, _ := c.StdoutPipe()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Process.Kill()
	a, _ := bufio.NewReader(o).ReadString('\n')
	t.Setenv("HOP_KEEP_DISPLAY", "1")
	t.Setenv("DISPLAY", ":99")
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("XDG_SESSION_TYPE", "x11")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(a))
	if CanLock() || Lock() == nil {
		t.Fatal("没有锁屏服务也说能锁")
	}
	b, err := dbus.Connect(os.Getenv("DBUS_SESSION_BUS_ADDRESS"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	s := fakeLocker{make(chan bool, 1)}
	b.Export(s, "/org/mate/ScreenSaver", "org.mate.ScreenSaver")
	b.RequestName("org.mate.ScreenSaver", 0)
	if !CanLock() {
		t.Fatal("没有找到锁屏服务")
	}
	if err := Lock(); err != nil || !<-s.locked {
		t.Fatal(err)
	}
}
