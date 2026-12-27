//go:build !linux && !windows && !(darwin && cgo)

package desk

import "errors"

func getClipboard() string                  { return "" }
func setClipboard(string)                   {}
func getClipboardImage() []byte             { return nil }
func watchClipboard() (func() bool, func()) { return func() bool { return false }, func() {} }
func useDesktopEnv()                        {}

// Notify 在这台电脑上弹出提示。urgent 是要人看到并处理的
func Notify(title, msg string, urgent bool) {}

func shut() bool { return false }

// CanLock 能不能替人锁屏，锁了以后还能远程进来解锁
func CanLock() bool { return false }

// Lock 锁屏
func Lock() error { return errors.ErrUnsupported }
