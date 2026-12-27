//go:build !(cgo && linux)

package platform

import "context"

/* 只有 Linux 有 Wayland */

var StateDir string

func live() wlInput                             { return nil }
func wlDisplays() []Display                     { return nil }
func wlOpen(int) (*Capture, error)              { return nil, nil }
func Wayland() bool                             { return false }
func Begin()                                    {}
func End()                                      {}
func Permitted() bool                           { return true }
func Permit(context.Context, func(error)) error { return nil }
func PortalOK() error                           { return nil }
