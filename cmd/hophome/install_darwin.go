package main

import (
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/lyibai/hophome/internal/host"

	"github.com/lyibai/hophome/internal/say"
)

const label = "io.github.lyibai.hophome"

func places() (app, agent string, err error) {
	h, err := os.UserHomeDir()
	return filepath.Join(h, "Applications", "HopHome.app"), filepath.Join(h, "Library", "LaunchAgents", label+".plist"), err
}

func plist(body string) []byte {
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>` + body + `</dict></plist>
`)
}

func esc(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

func domain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

// install 装成一个应用：macOS 按应用记住录屏和辅助功能的授权
func install(st *host.Store) (string, error) {
	app, agent, err := places()
	if err != nil {
		return "", err
	}
	exec.Command("/bin/launchctl", "bootout", domain()+"/"+label).Run()
	if err = halt(st); err != nil {
		return "", err
	}
	exe := filepath.Join(app, "Contents", "MacOS", "hophome")
	if err = copySelf(exe); err != nil {
		return "", err
	}
	info := plist("<key>CFBundleIdentifier</key><string>" + label + "</string><key>CFBundleName</key><string>HopHome</string><key>CFBundleExecutable</key><string>hophome</string><key>CFBundlePackageType</key><string>APPL</string><key>CFBundleShortVersionString</key><string>" + esc(strings.TrimPrefix(Version, "v")) + "</string><key>LSUIElement</key><true/><key>NSLocalNetworkUsageDescription</key><string>" + say.T("在同一个网络里时直接连接，不经过中继") + "</string><key>LSMinimumSystemVersion</key><string>13.0</string>")
	if err = os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), info, 0o644); err != nil {
		return "", err
	}
	if b, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", app).CombinedOutput(); err != nil {
		return "", errors.New(say.F("签名没有成功：%s", b))
	}
	if err = os.MkdirAll(filepath.Dir(agent), 0o755); err != nil {
		return "", err
	}
	env := ""
	if v := os.Getenv("HOPHOME_DIR"); v != "" { // 后台运行时也用同一份配置
		env = "<key>EnvironmentVariables</key><dict><key>HOPHOME_DIR</key><string>" + esc(st.Dir) + "</string></dict>"
	}
	a := plist("<key>Label</key><string>" + label + "</string><key>ProgramArguments</key><array><string>" + esc(exe) + "</string><string>run</string><string>-background</string></array><key>RunAtLoad</key><true/><key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict><key>LimitLoadToSessionType</key><string>Aqua</string>" + env)
	if err = os.WriteFile(agent, a, 0o644); err != nil {
		return "", err
	}
	if b, err := exec.Command("/bin/launchctl", "bootstrap", domain(), agent).CombinedOutput(); err != nil {
		return "", errors.New(say.F("没能开始运行：%s", b))
	}
	return app, nil
}

func uninstall(st *host.Store) error {
	app, agent, err := places()
	if err != nil {
		return err
	}
	exec.Command("/bin/launchctl", "bootout", domain()+"/"+label).Run()
	if err = halt(st); err != nil {
		return err
	}
	if err = os.Remove(agent); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.RemoveAll(app)
}
