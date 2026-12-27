//go:build !(darwin && cgo)

package desk

// Main 只有 macOS 需要把主线程留给系统
func Main(f func()) { f() }

// Access 只有 macOS 需要另外授权
func Access(bool) []string { return nil }
