//go:build !windows

package say

import (
	"os/exec"
	"runtime"
	"strings"
)

func system() string { // macOS 从图标打开或开机启动时没有 LANG
	if runtime.GOOS != "darwin" {
		return ""
	}
	b, _ := exec.Command("/usr/bin/defaults", "read", "-g", "AppleLanguages").Output()
	return strings.TrimLeft(string(b), "(\n\t \"")
}
