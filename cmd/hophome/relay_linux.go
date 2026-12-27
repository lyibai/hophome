package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/lyibai/hophome/internal/say"
)

const (
	serviceDir  = "/var/lib/hophome-relay"
	serviceExe  = "/usr/local/bin/hophome-relay"
	serviceFile = "/etc/systemd/system/hophome-relay.service"
)

func needRoot() error {
	if os.Getuid() != 0 {
		return errors.New("请在前面加 sudo 再运行")
	}
	return nil
}

func set(fs *flag.FlagSet, name string) (ok bool) {
	fs.Visit(func(f *flag.Flag) { ok = ok || f.Name == name })
	return
}

// unit 服务只能写自己的目录，不用 root 运行，只多给一项监听 80 和 443 的权限
func unit(args []string, share bool) (string, error) {
	out := []string{}
	for i := 0; i < len(args); i++ {
		n, _, eq := strings.Cut(strings.TrimLeft(args[i], "-"), "=")
		switch n {
		case "install":
			continue
		case "share", "certs": // 下面统一写
			if !eq {
				i++
			}
			continue
		}
		if strings.ContainsAny(args[i], "\"\\\n%$") {
			return "", errors.New("参数里有特殊字符，写不进服务里")
		}
		out = append(out, `"`+args[i]+`"`)
	}
	yes := "no"
	if share && !slices.Contains(out, `"-private"`) {
		yes = "yes"
	}
	return `[Unit]
Description=HopHome relay
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=` + serviceExe + ` relay ` + strings.Join(append(out, "-share", yes, "-certs", serviceDir), " ") + `
Environment=HOPHOME_LANG=` + map[bool]string{true: "zh", false: "en"}[say.T("不限") == "不限"] + `
User=hophome-relay
StateDirectory=hophome-relay
StateDirectoryMode=0700
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK
MemoryDenyWriteExecute=yes
LimitNOFILE=65536
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
`, nil
}

func sh(name string, a ...string) error {
	if b, err := exec.Command(name, a...).CombinedOutput(); err != nil {
		return errors.New(say.F("%s 没有成功：%s", name+" "+strings.Join(a, " "), strings.TrimSpace(string(b))))
	}
	return nil
}

func installRelay(args []string, share bool) error {
	u, err := unit(args, share)
	if err != nil {
		return err
	}
	if err = copySelf(serviceExe); err != nil {
		return err
	}
	if exec.Command("id", "hophome-relay").Run() != nil {
		if err = sh("useradd", "--system", "--home-dir", serviceDir, "--shell", "/usr/sbin/nologin", "hophome-relay"); err != nil {
			return err
		}
	}
	if err = sh("chown", "-R", "hophome-relay:", serviceDir); err != nil {
		return err
	}
	if err = os.WriteFile(serviceFile, []byte(u), 0o644); err != nil {
		return err
	}
	for _, a := range [][]string{{"daemon-reload"}, {"enable", "hophome-relay"}, {"restart", "hophome-relay"}} {
		if err = sh("systemctl", a...); err != nil {
			return err
		}
	}
	fmt.Println(say.T("中继已装成服务，开机会自动运行。请确认服务器的防火墙放行了 TCP 80、443 和 UDP 3478。\n查看记录：journalctl -u hophome-relay -e"))
	return nil
}

func removeRelay() error {
	if err := needRoot(); err != nil {
		return err
	}
	if _, err := os.Stat(serviceFile); err != nil {
		return errors.New("中继没有装成服务")
	}
	if err := sh("systemctl", "disable", "--now", "hophome-relay"); err != nil {
		return err
	}
	for _, p := range []string{serviceFile, serviceExe} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := sh("systemctl", "daemon-reload"); err != nil {
		return err
	}
	fmt.Println(say.F("已移除。证书和密钥还留在 %s，不需要时可以自己删掉", serviceDir))
	return nil
}
