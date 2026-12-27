//go:build cgo

package desk

import (
	"errors"
	"os/exec"

	"github.com/lyibai/hophome/internal/platform"
	"github.com/lyibai/hophome/internal/say"
)

func getClipboard() string                  { return platform.Clipboard() }
func setClipboard(s string)                 { platform.SetClipboard(s) }
func getClipboardImage() []byte             { return platform.ClipboardImage() }
func watchClipboard() (func() bool, func()) { return platform.WatchClipboard() }
func useDesktopEnv()                        {}

// Main 主线程留给系统的事件循环，f 在另一个 goroutine 里运行
func Main(f func()) { platform.Main(f) }

// Access 还缺哪些系统授权；ask 时让系统弹出提示
func Access(ask bool) (missing []string) {
	v := platform.Access(ask)
	if v&1 == 0 {
		missing = append(missing, say.T("录屏与系统录音"))
	}
	if v&2 == 0 {
		missing = append(missing, say.T("辅助功能"))
	}
	return
}

// script 文字用参数传入，不拼进脚本
func script(src string, args ...string) (string, error) {
	b, err := exec.Command("/usr/bin/osascript", append([]string{"-e", src}, args...)...).Output()
	return string(b), err
}

// Notify 在这台电脑上弹出提示。urgent 是要人看到并处理的
func Notify(title, msg string, _ bool) {
	script("on run a\ndisplay notification (item 2 of a) with title (item 1 of a)\nend run", title, msg)
}

func shut() bool { return false }

// CanLock 还没在真的 Mac 上确认锁屏以后能不能远程解锁，先不提供，免得把人关在外面
func CanLock() bool { return false }

// Lock 锁屏
func Lock() error { return errors.ErrUnsupported }
