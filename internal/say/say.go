// Package say 命令行的语言。源码里写中文，系统语言不是中文时查 en.go 换成英文
package say

import (
	"fmt"
	"os"
	"strings"
	"sync"
)

var zh = sync.OnceValue(func() bool {
	for _, k := range []string{"HOPHOME_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" && v != "C" && v != "C.UTF-8" && v != "POSIX" {
			return strings.HasPrefix(v, "zh")
		}
	}
	return strings.HasPrefix(system(), "zh")
})

// T 换成当前语言；没有译文时原样返回
func T(s string) string {
	if e, ok := en[s]; ok && !zh() {
		return e
	}
	return s
}

func F(s string, a ...any) string { return fmt.Sprintf(T(s), a...) }

// Err 把错误也换成当前语言。错误常是「前半句：原因」，逐段换
func Err(err error) string { return Line(err.Error()) }

// Line 「前半句：后半句」逐段换
func Line(s string) string {
	p := strings.Split(s, "：")
	for i := range p {
		p[i] = T(p[i])
	}
	if zh() {
		return strings.Join(p, "：")
	}
	return strings.Join(p, ": ")
}
