// 一跳到家（HopHome）：远程自己的电脑，不用账号，也不用搭服务器
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/acme/autocert"
	"rsc.io/qr"

	"github.com/lyibai/hophome/internal/host"
	"github.com/lyibai/hophome/internal/relay"
	"github.com/lyibai/hophome/web"
)

var Version = "dev"

const usage = `一跳到家（HopHome） %s

在要被远程的电脑上：
  hophome setup -relay https://中继地址   设置中继和操作界面的网址
  hophome run                             开始运行；还没有配对过设备时会显示二维码
  hophome pair [-view]                    再配对一台设备（-view 只能看，不能操作）
  hophome devices                         已配对的设备
  hophome allow <编号> view|control       改成只能看，或可以操作
  hophome remove <编号>                   移除一台设备，正在进行的远程会马上断开
  hophome log [-clear]                    连接记录，只存在这台电脑上

在服务器上：
  hophome relay -domain 你的域名          运行中继和操作界面，自动申请证书

各命令的参数：hophome <命令> -h
`

func main() {
	log.SetFlags(log.Ltime)
	if len(os.Args) < 2 {
		fmt.Printf(usage, Version)
		return
	}
	d, _ := os.UserConfigDir()
	if v := os.Getenv("HOPHOME_DIR"); v != "" {
		d = v
	} else {
		d = filepath.Join(d, "hophome")
	}
	if err := run(os.Args[1], os.Args[2:], &host.Store{Dir: d}); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, "出错了："+err.Error())
		os.Exit(1)
	}
}

func run(cmd string, args []string, st *host.Store) error {
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch cmd {
	case "setup":
		rs := fs.String("relay", "", "中继地址，多个用逗号分开")
		page := fs.String("page", "", "操作界面的网址，不填就用第一台中继的")
		stun := fs.String("stun", "", "帮忙查出公网地址的 STUN 服务器，多个用逗号分开；不填就用中继自带的")
		name := fs.String("name", "", "这台电脑的名字")
		fs.Parse(args)
		h, _ := os.Hostname()
		if _, err := st.Init(h); err != nil {
			return err
		}
		return st.Edit(func(c *host.Config) error {
			if *rs != "" {
				c.Relays, c.STUN = nil, nil
				for _, r := range strings.Split(*rs, ",") {
					u, err := url.Parse(strings.TrimRight(strings.TrimSpace(r), "/"))
					if err != nil || u.Host == "" || (u.Scheme != "https" && !local(u.Hostname())) {
						return fmt.Errorf("中继地址要以 https:// 开头：%s", r)
					}
					c.Relays = append(c.Relays, u.String())
					c.STUN = append(c.STUN, "stun:"+u.Hostname()+":3478")
				}
				c.Page = c.Relays[0]
			}
			if *page != "" {
				c.Page = *page
			}
			if *stun != "" {
				c.STUN = strings.Split(*stun, ",")
			}
			if *name != "" {
				c.Name = *name
			}
			if len(c.Relays) == 0 {
				return errors.New("请用 -relay 指定至少一台中继")
			}
			fmt.Printf("已保存。电脑名：%s\n中继：%s\n操作界面：%s\n", c.Name, strings.Join(c.Relays, "、"), c.Page)
			return nil
		})
	case "run":
		fs.Parse(args)
		c, err := st.Load()
		if err != nil {
			return errors.New("还没有设置，请先运行：hophome setup -relay https://中继地址")
		}
		if len(c.Devices) == 0 {
			if err := invite(st, false); err != nil {
				return err
			}
		}
		return host.New(st).Run(ctx)
	case "pair":
		view := fs.Bool("view", false, "这台设备只能看，不能操作")
		fs.Parse(args)
		return invite(st, *view)
	case "devices":
		fs.Parse(args)
		c, err := st.Load()
		if err != nil {
			return err
		}
		if len(c.Devices) == 0 {
			fmt.Println("还没有配对任何设备。运行 hophome pair 显示二维码。")
		}
		for _, d := range c.Devices {
			p := "可以操作"
			if d.ViewOnly {
				p = "只能看"
			}
			fmt.Printf("%s  %s  %s  %s 配对\n", d.ID(), d.Name, p, d.Added.Local().Format("02/01/2006 15:04"))
		}
	case "allow":
		fs.Parse(args)
		if fs.NArg() != 2 || !slices.Contains([]string{"view", "control"}, fs.Arg(1)) {
			return errors.New("用法：hophome allow <编号> view|control")
		}
		return st.Edit(func(c *host.Config) error {
			for i := range c.Devices {
				if c.Devices[i].ID() == fs.Arg(0) {
					c.Devices[i].ViewOnly = fs.Arg(1) == "view"
					fmt.Println("已修改")
					return nil
				}
			}
			return errors.New("没有这个编号的设备")
		})
	case "remove":
		fs.Parse(args)
		if fs.NArg() != 1 {
			return errors.New("用法：hophome remove <编号>")
		}
		if err := st.Remove(fs.Arg(0)); err != nil {
			return err
		}
		fmt.Println("已移除")
	case "log":
		clear := fs.Bool("clear", false, "清除连接记录")
		fs.Parse(args)
		if *clear {
			return st.ClearRecords()
		}
		for _, r := range st.Records() {
			fmt.Printf("%s  %s  %s（%s）\n", r.At.Local().Format("02/01/2006 15:04:05"), r.What, r.Name, r.Device)
		}
	case "relay":
		return serve(ctx, fs, args)
	case "version":
		fmt.Println(Version)
	default:
		fmt.Printf(usage, Version)
		return errors.New("没有这个命令：" + cmd)
	}
	return nil
}

func local(h string) bool { return h == "localhost" || h == "127.0.0.1" || h == "::1" }

func invite(st *host.Store, view bool) error {
	c, err := st.NewInvite(view, 10*time.Minute)
	if err != nil {
		return err
	}
	l := c.Link()
	q, err := qr.Encode(l, qr.L)
	if err != nil {
		return err
	}
	fmt.Println(draw(q))
	fmt.Printf("用手机扫码，或在另一台电脑的浏览器里打开：\n\n%s\n\n只能用一次，10 分钟内有效。不要发给别人：拿到它的人就能连上这台电脑。\n\n", l)
	return nil
}

// draw 用上下半格字符画二维码，四周留白
func draw(q *qr.Code) string {
	var b strings.Builder
	black := func(x, y int) bool { return x >= 0 && y >= 0 && x < q.Size && y < q.Size && q.Black(x, y) }
	for y := -2; y < q.Size+2; y += 2 {
		b.WriteString("\x1b[97;40m")
		for x := -2; x < q.Size+2; x++ {
			switch u, d := black(x, y), black(x, y+1); { // 白块画出来，黑块留底色
			case !u && !d:
				b.WriteString("█")
			case !u:
				b.WriteString("▀")
			case !d:
				b.WriteString("▄")
			default:
				b.WriteString(" ")
			}
		}
		b.WriteString("\x1b[0m\n")
	}
	return b.String()
}

func serve(ctx context.Context, fs *flag.FlagSet, args []string) error {
	l := relay.Default
	domain := fs.String("domain", "", "域名；填了就监听 80 和 443，并自动申请证书")
	listen := fs.String("listen", "127.0.0.1:8480", "不填域名时监听这里，由前面的反向代理提供 HTTPS")
	certs := fs.String("certs", "certs", "证书存在哪个目录")
	stun := fs.String("stun", ":3478", "STUN 的 UDP 端口，帮设备查出自己的公网地址；留空不开")
	page := fs.Bool("page", true, "同时提供操作界面")
	proxy := fs.Bool("proxy", false, "前面有反向代理，从 X-Forwarded-For 取来源地址")
	mbps := fs.Int("mbps", l.Rate*8/1e6, "每个会话每个方向的上限，Mbit/s")
	fs.IntVar(&l.Sessions, "sessions", l.Sessions, "同时转发的会话数上限")
	fs.IntVar(&l.PerIP, "per-ip", l.PerIP, "同一来源同时的连接数上限")
	fs.Parse(args)
	l.Rate = max(1, *mbps) * 1e6 / 8
	r := relay.New(l)
	r.Proxy = *proxy
	m := http.NewServeMux()
	m.Handle("/v1/", r.Handler())
	if *page {
		m.Handle("/", web.Handler())
	}
	if *stun != "" {
		go func() {
			if err := relay.STUN(ctx, *stun); err != nil && ctx.Err() == nil {
				log.Printf("STUN 没有启动：%v", err)
			}
		}()
	}
	s := &http.Server{Handler: m, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	go func() { <-ctx.Done(); s.Close() }()
	var err error
	if *domain != "" {
		a := autocert.Manager{Prompt: autocert.AcceptTOS, Cache: autocert.DirCache(*certs), HostPolicy: autocert.HostWhitelist(*domain)}
		go func() {
			h := &http.Server{Addr: ":80", Handler: a.HTTPHandler(nil), ReadHeaderTimeout: 10 * time.Second}
			log.Printf("80 端口：%v", h.ListenAndServe())
		}()
		s.Addr, s.TLSConfig = ":443", a.TLSConfig()
		log.Printf("中继已启动：https://%s", *domain)
		err = s.ListenAndServeTLS("", "")
	} else {
		s.Addr = *listen
		log.Printf("中继已启动：http://%s（需要在前面加 HTTPS）", *listen)
		err = s.ListenAndServe()
	}
	if ctx.Err() != nil {
		return nil
	}
	return err
}
