//go:build !linux && !darwin && !windows

package main

import (
	"errors"

	"github.com/lyibai/hophome/internal/host"
)

func install(*host.Store) (string, error) { return "", errors.New("这个系统不支持自动运行") }
func uninstall(*host.Store) error         { return errors.New("这个系统不支持自动运行") }
