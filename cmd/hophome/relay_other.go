//go:build !linux

package main

import (
	"errors"
	"flag"
)

const serviceDir = ""

func set(*flag.FlagSet, string) bool { return true }
func needRoot() error                { return errors.New("只有 Linux 服务器可以装成服务") }
func installRelay([]string, bool) error {
	return errors.New("只有 Linux 服务器可以装成服务")
}
func removeRelay() error { return errors.New("只有 Linux 服务器可以装成服务") }
