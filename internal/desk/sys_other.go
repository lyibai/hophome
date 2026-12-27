//go:build !linux && !windows && !(darwin && cgo)

package desk

func getClipboard() string                  { return "" }
func setClipboard(string)                   {}
func getClipboardImage() []byte             { return nil }
func watchClipboard() (func() bool, func()) { return func() bool { return false }, func() {} }
func useDesktopEnv()                        {}

// Notify 在这台电脑上弹出提示
func Notify(title, msg string) {}
