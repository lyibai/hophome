package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"time"

	"github.com/pion/stun/v4"

	"github.com/lyibai/hophome/internal/roster"
	"github.com/lyibai/hophome/internal/say"
	"github.com/lyibai/hophome/internal/signed"
)

/* ---- 名单和发布的签名，给维护者用。私钥只在维护者自己的电脑上 ---- */

const listUsage = `hophome list keygen -out 私钥文件                          新建签名用的密钥
hophome list check [-base 旧条目.json] 条目.json           逐台检查能不能用、是否符合准入要求；给了旧的就只查新加和改过的
hophome list sign -key 私钥文件 [-name 名字] [-days 30] 条目.json   签名，结果输出到屏幕
hophome list verify -pub 公钥 名单.json                    核对一份签过名的名单
`

func readKey(p string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	s, err := base64.RawURLEncoding.DecodeString(string(b))
	if err != nil || len(s) != ed25519.SeedSize {
		return nil, errors.New("这不是私钥文件")
	}
	return ed25519.NewKeyFromSeed(s), nil
}

func listCmd(ctx context.Context, args []string) error {
	if len(args) == 0 {
		fmt.Print(say.T(listUsage))
		return nil
	}
	fs := flag.NewFlagSet("list "+args[0], flag.ExitOnError)
	key := fs.String("key", "", say.T("私钥文件"))
	pub := fs.String("pub", "", say.T("公钥"))
	out := fs.String("out", "", say.T("存到哪个文件"))
	name := fs.String("name", "HopHome", say.T("名单的名字"))
	days := fs.Int("days", 30, say.T("多少天后过期，过期前要重新签"))
	base := fs.String("base", "", say.T("旧的条目文件，里面没变的不再检查"))
	fs.Parse(args[1:])
	entries := func() ([]roster.Entry, error) { return readEntries(fs.Arg(0)) }
	switch args[0] {
	case "keygen":
		if *out == "" {
			return errors.New("请用 -out 指定私钥存在哪里")
		}
		p, k, err := ed25519.GenerateKey(nil)
		if err != nil {
			return err
		}
		f, err := os.OpenFile(*out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) // 不覆盖已有的
		if err != nil {
			return err
		}
		defer f.Close()
		if _, err = f.WriteString(base64.RawURLEncoding.EncodeToString(k.Seed())); err != nil {
			return err
		}
		fmt.Println(say.F("私钥已存到 %s。请离线备份，不要放进代码仓库。\n公钥（可以公开）：%s", *out, base64.RawURLEncoding.EncodeToString(p)))
	case "check":
		es, err := entries()
		if err != nil {
			return err
		}
		if _, err = roster.Sign(make(ed25519.PrivateKey, ed25519.PrivateKeySize), roster.List{At: time.Now(), Until: time.Now().Add(time.Hour), Relays: es}); err != nil {
			return err
		}
		var old []roster.Entry
		if *base != "" {
			if err := readJSON(*base, &old); err != nil {
				return err
			}
		}
		bad := 0
		for _, e := range es {
			if slices.ContainsFunc(old, func(o roster.Entry) bool { return reflect.DeepEqual(o, e) }) {
				continue
			}
			if err := probe(ctx, e); err != nil {
				bad++
				fmt.Printf("✗ %s  %s\n", e.URL, say.Err(err))
			} else {
				fmt.Printf("✓ %s\n", e.URL)
			}
		}
		if bad > 0 {
			return errors.New(say.F("%d 台不符合要求", bad))
		}
	case "sign":
		k, err := readKey(*key)
		if err != nil {
			return err
		}
		es, err := entries()
		if err != nil {
			return err
		}
		b, err := roster.Sign(k, roster.List{Name: *name, At: time.Now().UTC(), Until: time.Now().UTC().AddDate(0, 0, *days), Relays: es})
		if err != nil {
			return err
		}
		fmt.Println(string(b))
	case "verify":
		p, err := base64.RawURLEncoding.DecodeString(*pub)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(fs.Arg(0))
		if err != nil {
			return err
		}
		l, err := roster.Open(p, b, time.Now())
		if err != nil {
			return err
		}
		fmt.Println(say.F("签名正确。「%s」，%d 台中继，%s 到期", l.Name, len(l.Relays), l.Until.Local().Format("02/01/2006")))
	default:
		fmt.Print(say.T(listUsage))
	}
	return nil
}

func readJSON(p string, v any) error {
	b, err := os.ReadFile(p)
	if err == nil {
		err = json.Unmarshal(b, v)
	}
	return err
}

// gone 撤下的中继，和条目放在同一个目录的 removed.json 里，谁都能看到原因
type gone struct {
	URL    string `json:"url"`
	Date   string `json:"date"`   // 撤下的日期，日/月/年
	Reason string `json:"reason"` // 查到了什么
	Back   string `json:"back"`   // 改好以后怎么回来
}

// readEntries 读条目，顺便拦下已经撤下的，免得不小心又签进去
func readEntries(p string) (es []roster.Entry, err error) {
	if err = readJSON(p, &es); err != nil {
		return nil, err
	}
	var no []gone
	if err = readJSON(filepath.Join(filepath.Dir(p), "removed.json"), &no); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, g := range no {
		if _, err := time.Parse("02/01/2006", g.Date); err != nil || g.URL == "" || g.Reason == "" || g.Back == "" {
			return nil, errors.New(say.F("removed.json 里 %s 这一条要写清日期、原因和怎么回来", g.URL))
		}
		if slices.ContainsFunc(es, func(e roster.Entry) bool { return e.URL == g.URL }) {
			return nil, errors.New(say.F("%s 已经在 %s 撤下：%s", g.URL, g.Date, g.Reason))
		}
	}
	return es, nil
}

// probe 准入检查：证书有效、愿意分享、能查公网地址、不开着别的网页
func probe(ctx context.Context, e roster.Entry) error {
	c, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	get := func(path string) (*http.Response, error) {
		q, err := http.NewRequestWithContext(c, "GET", e.URL+path, nil)
		if err != nil {
			return nil, err
		}
		return http.DefaultClient.Do(q)
	}
	r, err := get("/v1/status")
	if err != nil {
		return err
	}
	defer r.Body.Close()
	var s struct {
		Open *bool
		Key  []byte
	}
	if r.StatusCode != 200 || json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&s) != nil || s.Open == nil {
		return errors.New("不是 HopHome 中继，或版本太旧")
	}
	if len(e.Key) > 0 && string(e.Key) != string(s.Key) {
		return errors.New("公钥和名单里写的不一样")
	}
	if !*s.Open {
		return errors.New("没有打开分享，或现在不在分享的时段、额度用完了")
	}
	if p, err := get("/"); err == nil {
		p.Body.Close()
		if p.StatusCode == 200 {
			return errors.New("同时提供了操作界面，公共中继不允许这样")
		}
	}
	u, _ := url.Parse(e.URL)
	_, err = askSTUN(net.JoinHostPort(u.Hostname(), "3478"))
	return err
}

// askSTUN 问出自己的公网地址，顺便看 UDP 通不通
func askSTUN(addr string) (string, error) {
	x, err := net.Dial("udp", addr)
	if err != nil {
		return "", err
	}
	defer x.Close()
	m := stun.MustBuild(stun.TransactionID, stun.BindingRequest)
	b := make([]byte, 1500)
	for range 3 {
		x.Write(m.Raw)
		x.SetReadDeadline(time.Now().Add(time.Second))
		n, err := x.Read(b)
		if err != nil || !stun.IsMessage(b[:n]) {
			continue
		}
		r := &stun.Message{Raw: b[:n]}
		var a stun.XORMappedAddress
		if r.Decode() == nil && a.GetFrom(r) == nil {
			return a.IP.String(), nil
		}
	}
	return "", errors.New("UDP 3478 没有回应，防火墙可能没有放行")
}

/* ---- 更新 ---- */

var (
	updateKey = "" // 发布签名的公钥，由维护者填入
	updateURL = "https://github.com/lyibai/hophome/releases/latest/download/"
)

func releaseCmd(args []string) error {
	fs := flag.NewFlagSet("release", flag.ExitOnError)
	key := fs.String("key", "", say.T("私钥文件"))
	v := fs.String("version", "", say.T("版本号，例如 v0.2.0"))
	fs.Parse(args)
	k, err := readKey(*key)
	if err != nil {
		return err
	}
	b, err := signed.Dir(k, *v, fs.Arg(0))
	if err != nil {
		return err
	}
	p := filepath.Join(fs.Arg(0), "release.json")
	fmt.Println(p)
	return os.WriteFile(p, append(b, '\n'), 0o644)
}

func update(ctx context.Context, fs *flag.FlagSet, args []string) error {
	check := fs.Bool("check", false, say.T("只看有没有新版本"))
	fs.Parse(args)
	key, _ := base64.RawURLEncoding.DecodeString(updateKey)
	if len(key) == 0 || Asset == "" {
		return errors.New("这是自己编译的版本，不能自动更新。请重新拉取源码编译")
	}
	b, err := fetch(ctx, updateURL+"release.json", 1<<20)
	if err != nil {
		return err
	}
	r, err := signed.Open(key, b)
	if err != nil {
		return err
	}
	if !r.Newer(Version) {
		fmt.Println(say.F("已经是最新版本 %s", Version))
		return nil
	}
	fmt.Println(say.F("有新版本 %s，现在是 %s", r.Version, Version))
	if *check {
		return nil
	}
	if b, err = fetch(ctx, updateURL+Asset, 200<<20); err != nil {
		return err
	}
	if err = r.Check(Asset, b); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return err
	}
	if err = signed.Replace(exe, b); err != nil {
		return err
	}
	fmt.Println(say.T("已更新，签名核对无误。重新运行后生效"))
	if runtime.GOOS == "darwin" {
		fmt.Println(say.T("macOS 可能会要求重新允许录屏和辅助功能"))
	}
	return nil
}

func fetch(ctx context.Context, u string, most int64) ([]byte, error) {
	c, stop := context.WithTimeout(ctx, 10*time.Minute)
	defer stop()
	q, err := http.NewRequestWithContext(c, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	r, err := http.DefaultClient.Do(q)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, errors.New(say.F("下载失败：%s", r.Status))
	}
	return io.ReadAll(io.LimitReader(r.Body, most))
}
