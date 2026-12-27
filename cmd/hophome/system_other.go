//go:build !windows

package main

import (
	"context"
	"errors"

	"github.com/lyibai/hophome/internal/host"
)

/* 系统服务只有 Windows 需要：在其他系统上，锁屏也在用户自己的桌面里 */

func systemDir() string { return "" }

func installSystem(context.Context, *host.Store, string) error {
	return errors.New("只有 Windows 需要 -system")
}
func needAdmin() error                    { return nil }
func uninstallSystem(bool) error          { return nil }
func runService() error                   { return errors.New("只能由 Windows 启动") }
func runHelper(ctx context.Context) error { return errors.New("只能由 Windows 启动") }
