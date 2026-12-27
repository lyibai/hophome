package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/lyibai/hophome/internal/host"
)

// 用桌面的「登录时自动启动」，不用系统服务：只有登录以后才有屏幕可以远程，也不需要管理员权限
func places() (exe, auto string, err error) {
	h, err := os.UserHomeDir()
	if err != nil {
		return
	}
	c := os.Getenv("XDG_CONFIG_HOME")
	if c == "" {
		c = filepath.Join(h, ".config")
	}
	return filepath.Join(h, ".local", "bin", "hophome"), filepath.Join(c, "autostart", "hophome.desktop"), nil
}

func install(st *host.Store) (string, error) {
	exe, auto, err := places()
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(exe, "\"`$\\%\n") {
		return "", errors.New("用户文件夹的名字里有特殊字符，装不了")
	}
	if err = halt(st); err != nil {
		return "", err
	}
	if err = copySelf(exe); err != nil {
		return "", err
	}
	if err = os.MkdirAll(filepath.Dir(auto), 0o755); err != nil {
		return "", err
	}
	d := "[Desktop Entry]\nType=Application\nName=HopHome\nName[zh_CN]=一跳到家\nExec=\"" + exe + "\" run -background\nTerminal=false\nX-GNOME-Autostart-enabled=true\n"
	if err = os.WriteFile(auto, []byte(d), 0o644); err != nil {
		return "", err
	}
	return exe, launch(exe, "run", "-background")
}

func uninstall(st *host.Store) error {
	exe, auto, err := places()
	if err != nil {
		return err
	}
	if err = halt(st); err != nil {
		return err
	}
	for _, p := range []string{auto, exe, exe + ".old"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
