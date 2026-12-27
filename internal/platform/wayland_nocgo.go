//go:build linux && !cgo

package platform

func ClipText() (string, bool)             { return "", false }
func ClipPNG() ([]byte, bool)              { return nil, false }
func SetClipText(string) bool              { return false }
func ClipWatch() func() (changed, ok bool) { return func() (bool, bool) { return false, false } }
