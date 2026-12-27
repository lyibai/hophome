package main

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/acme/autocert"
	"golang.org/x/term"

	"github.com/lyibai/hophome/internal/ipcert"
	"github.com/lyibai/hophome/internal/relay"
	"github.com/lyibai/hophome/internal/roster"
	"github.com/lyibai/hophome/internal/say"
	"github.com/lyibai/hophome/web"
)

// station 中继自己要记住的东西
type station struct {
	Seed  []byte `json:"seed"`            // 主人的私钥，给自己的电脑开凭证用
	Share *bool  `json:"share,omitempty"` // 要不要分享，第一次运行时问过的结果
	Month string `json:"month"`
	Used  int64  `json:"used"`
	file  string
}

func openStation(dir string) (*station, error) {
	s := &station{file: filepath.Join(dir, "relay.json")}
	b, err := os.ReadFile(s.file)
	if err == nil {
		if err = json.Unmarshal(b, s); err == nil && len(s.Seed) != ed25519.SeedSize {
			err = errors.New("配置文件不完整：" + s.file)
		}
		return s, err
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	_, k, err := ed25519.GenerateKey(nil)
	if err != nil {
		return nil, err
	}
	s.Seed = k.Seed()
	return s, s.save()
}

func (s *station) save() error {
	if err := os.MkdirAll(filepath.Dir(s.file), 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(s)
	if err := os.WriteFile(s.file+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(s.file+".new", s.file)
}

func (s *station) key() ed25519.PrivateKey { return ed25519.NewKeyFromSeed(s.Seed) }

const shareText = `要不要把这台中继也分享给其他人用？

  · 别人连不通时，会经过这台服务器转发。转发的是加密后的数据，你看不到内容，也解不开。
  · 会用掉你的流量和带宽，都有上限：同时最多 %d 个会话，合计 %s，每月 %s。可以用参数改。
  · 你自己的电脑永远优先，不受这些限制。
  · 你会看到来连接的设备的 IP 地址，对方也会知道你服务器的地址。
  · 请先确认服务商和当地法律允许。服务器在中国大陆的，在法律问题确认之前请不要分享。
  · 随时可以用 -share no 关掉。
`

func relayCmd(ctx context.Context, fs *flag.FlagSet, args []string) error {
	l := relay.Default
	dir := "certs"
	if _, err := os.Stat(dir); err != nil {
		if _, err := os.Stat(serviceDir); err == nil { // 装成服务的中继把东西放在这里
			dir = serviceDir
		}
	}
	if len(args) > 0 && args[0] == "uninstall" {
		return removeRelay()
	}
	if len(args) > 0 && args[0] == "vouch" {
		fs.StringVar(&dir, "certs", dir, say.T("中继运行时用的那个目录"))
		fs.Parse(args[1:])
		if fs.NArg() != 1 {
			return errors.New("用法：hophome relay vouch <编号>，编号在电脑上用 hophome id 查看")
		}
		s, err := openStation(dir)
		if err != nil {
			return err
		}
		fmt.Println(say.F("在那台电脑上运行：\nhophome setup -vouch %s", roster.Vouch(s.key(), fs.Arg(0))))
		return nil
	}
	domain := fs.String("domain", "", say.T("域名；填了就监听 80 和 443，并自动申请证书"))
	ip := fs.String("ip", "", say.T("没有域名时填公网 IP，自动申请 IP 地址证书"))
	listen := fs.String("listen", "127.0.0.1:8480", say.T("域名和 IP 都不填时监听这里，由前面的反向代理提供 HTTPS"))
	fs.StringVar(&dir, "certs", dir, say.T("证书和密钥存在哪个目录"))
	stun := fs.String("stun", ":3478", say.T("STUN 的 UDP 端口，帮设备查出自己的公网地址；留空不开"))
	page := fs.String("page", "auto", say.T("同时提供操作界面：yes 或 no。不填时，分享的中继不提供"))
	proxy := fs.Bool("proxy", false, say.T("前面有反向代理，从 X-Forwarded-For 取来源地址"))
	share := fs.String("share", "", say.T("分享给其他人用：yes 或 no。不填时在终端里会问一次，其他情况按 no"))
	private := fs.Bool("private", false, say.T("只给自己的电脑用，其他人不能挂号；要先给电脑开凭证"))
	owner := fs.String("owner", "", say.T("分享时显示的提供者名字"))
	region := fs.String("region", "", say.T("服务器的大致地区，例如 Sydney"))
	list := fs.String("list", "", say.T("中继名单，写成 网址#公钥；用来认出其他贡献者"))
	mbps := fs.Int("mbps", l.Rate*8/1e6, say.T("每个会话每个方向的上限，Mbit/s"))
	total := fs.Int("total", 100, say.T("替别人转发的合计上限，Mbit/s，0 是不限"))
	month := fs.Int("month", 500, say.T("每月替别人转发的上限，GB，0 是不限"))
	hours := fs.String("hours", "", say.T("只在这个时段替别人转发，按服务器时间，例如 1-7；不填是全天"))
	fs.IntVar(&l.Sessions, "sessions", l.Sessions, say.T("同时转发的会话数上限"))
	fs.IntVar(&l.Each, "each", l.Each, say.T("同一台电脑、同一来源同时的会话数上限"))
	fs.IntVar(&l.PerIP, "per-ip", l.PerIP, say.T("同一来源同时的连接数上限"))
	inst := fs.Bool("install", false, say.T("装成系统服务，开机自动运行；要用 sudo，用 hophome relay uninstall 移除"))
	fs.Parse(args)
	if *inst {
		if err := needRoot(); err != nil {
			return err
		}
		if *domain == "" && *ip == "" && !set(fs, "listen") {
			return errors.New("请同时填 -domain 或 -ip")
		}
		dir = serviceDir
	}
	s, err := openStation(dir)
	if err != nil {
		return err
	}
	l.Rate = max(1, *mbps) * 1e6 / 8
	l.Total = max(0, *total) * 1e6 / 8
	l.Month = int64(max(0, *month)) * 1e9
	if *hours != "" {
		if _, err := fmt.Sscanf(*hours, "%d-%d", &l.From, &l.To); err != nil || l.From < 0 || l.From > 23 || l.To < 0 || l.To > 24 {
			return errors.New("时段要写成 1-7 这样")
		}
		l.To %= 24
	}
	switch *share {
	case "yes", "no":
		v := *share == "yes"
		s.Share = &v
	case "":
		if s.Share == nil && !*private && term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) {
			lim := func(n int, u string) string {
				if n <= 0 {
					return say.T("不限")
				}
				return fmt.Sprintf("%d %s", n, u)
			}
			fmt.Println(say.F(shareText, l.Sessions, lim(*total, "Mbit/s"), lim(*month, "GB")))
			a := strings.ToLower(ask(say.T("分享请直接按回车，不分享请输入 n：")))
			v := a == "" || a == "y" || a == "yes"
			s.Share = &v
		}
	default:
		return errors.New("-share 只能填 yes 或 no")
	}
	if err := s.save(); err != nil {
		return err
	}
	if *inst {
		return installRelay(args, s.Share != nil && *s.Share)
	}
	pub := s.key().Public().(ed25519.PublicKey)
	r := relay.New(l)
	r.Proxy, r.Key, r.Private = *proxy, pub, *private
	on := s.Share != nil && *s.Share && !*private
	r.Info = map[string]any{"version": Version, "share": on, "region": *region, "key": []byte(pub)}
	if t := time.Now().Format("2006-01"); s.Month == t {
		r.SetMonth(s.Used)
	} else {
		s.Month = t
	}
	go func() { // 流量记到文件里，重启也不会重新算
		for {
			select {
			case <-ctx.Done():
			case <-time.After(time.Minute):
			}
			if t := time.Now().Format("2006-01"); t != s.Month {
				s.Month = t
				r.SetMonth(0)
			}
			s.Used = r.Month()
			if err := s.save(); err != nil {
				log.Print(say.Err(err))
			}
			if ctx.Err() != nil {
				return
			}
		}
	}()
	r.Seed = s.key()
	friends(ctx, r, dir, *list, on)
	m := http.NewServeMux()
	m.Handle("/v1/", r.Handler())
	if *page == "yes" || (*page == "auto" && !on) {
		m.Handle("/", web.Handler())
	} else {
		m.HandleFunc("/", http.NotFound)
	}
	if *stun != "" {
		go func() {
			if err := relay.STUN(ctx, *stun); err != nil && ctx.Err() == nil {
				log.Print(say.F("STUN 没有启动：%s", say.Err(err)))
			}
		}()
	}
	h := &http.Server{Handler: m, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	go func() { <-ctx.Done(); h.Close() }()
	at := ""
	port80 := func(x http.Handler) {
		p := &http.Server{Addr: ":80", Handler: x, ReadHeaderTimeout: 10 * time.Second}
		go func() { <-ctx.Done(); p.Close() }()
		if err := p.ListenAndServe(); ctx.Err() == nil {
			log.Print(say.F("80 端口：%s", say.Err(err)))
		}
	}
	switch {
	case *domain != "":
		a := autocert.Manager{Prompt: autocert.AcceptTOS, Cache: autocert.DirCache(dir), HostPolicy: autocert.HostWhitelist(*domain)}
		go port80(a.HTTPHandler(nil))
		h.TLSConfig, at = a.TLSConfig(), "https://"+*domain
	case *ip != "":
		a := net.ParseIP(*ip)
		if a == nil || a.IsPrivate() || a.IsLoopback() {
			return errors.New("-ip 要填公网 IP 地址")
		}
		c := &ipcert.Manager{IP: a, Dir: dir}
		go port80(c.Handler())
		go c.Run(ctx)
		h.TLSConfig, at = c.TLS(), "https://"+strings.TrimSuffix(net.JoinHostPort(a.String(), ""), ":")
	default:
		h.Addr = *listen
		log.Print(say.F("中继已启动：http://%s（需要在前面加 HTTPS）", *listen))
	}
	if on {
		log.Print(say.T("正在分享给其他人用。关掉请加 -share no"))
		if at != "" {
			b, _ := json.Marshal(roster.Entry{URL: at, Owner: *owner, Region: *region, Key: pub})
			log.Print(say.F("想进入公共名单，请按 CONTRIBUTING.md 提交这一条：\n%s", b))
		}
	} else {
		log.Print(say.T("没有分享，不会进公共名单；但知道地址的人仍然能用。只想给自己用请加 -private，想分享请加 -share yes"))
	}
	if at != "" {
		h.Addr = ":443"
		log.Print(say.F("中继已启动：%s", at))
		err = h.ListenAndServeTLS("", "")
	} else {
		err = h.ListenAndServe()
	}
	if ctx.Err() != nil {
		time.Sleep(200 * time.Millisecond) // 让流量记录写完
		return nil
	}
	return err
}

// friends 定期取名单，认出其他贡献者的电脑和中继。hop 是愿不愿意替人接力
func friends(ctx context.Context, r *relay.Relay, dir, list string, hop bool) {
	src := roster.Default()
	if list != "" {
		s, err := source(list)
		if err != nil {
			log.Print(say.Err(err))
			return
		}
		src = []roster.Source{s}
	}
	if len(src) == 0 {
		return
	}
	var keys, urls atomic.Pointer[[]string]
	r.Friends = func(k []byte) bool {
		p := keys.Load()
		return p != nil && slices.Contains(*p, string(k))
	}
	if hop {
		r.Peers = func(u string) bool {
			p := urls.Load()
			return p != nil && slices.Contains(*p, u)
		}
	}
	go func() {
		for {
			ks, us, wait := []string{}, []string{}, 6*time.Hour
			for i, s := range src {
				l, err := roster.Fetch(ctx, s, filepath.Join(dir, fmt.Sprintf("list-%d.json", i)))
				if err != nil {
					log.Print(say.Err(err))
					wait = 5 * time.Minute // 可能是网络还没好，早点再试
					continue
				}
				for _, e := range l.Relays {
					us = append(us, e.URL)
					if len(e.Key) == ed25519.PublicKeySize {
						ks = append(ks, string(e.Key))
					}
				}
			}
			keys.Store(&ks)
			urls.Store(&us)
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}()
}
