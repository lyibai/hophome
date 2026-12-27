//go:build !(cgo && linux)

package platform

import (
	"context"
	"unsafe"
)

/* 只有 Linux 有 Wayland */

var StateDir string

type wlCap struct{}

func (*wlCap) next(int) (int, unsafe.Pointer, int) { return -1, nil, 0 }
func (*wlCap) cursor() Cursor                      { return Cursor{} }
func (*wlCap) close()                              {}

type wlSession struct{}

func (*wlSession) move(int, int)    {}
func (*wlSession) button(int, bool) {}
func (*wlSession) wheel(int, int)   {}
func (*wlSession) key(int, bool)    {}
func (*wlSession) text(string)      {}

func live() *wlSession                          { return nil }
func wlDisplays() []Display                     { return nil }
func wlOpen(int) (*Capture, error)              { return nil, nil }
func Wayland() bool                             { return false }
func Begin()                                    {}
func End()                                      {}
func Permitted() bool                           { return true }
func Permit(context.Context, func(error)) error { return nil }
func PortalOK() error                           { return nil }
