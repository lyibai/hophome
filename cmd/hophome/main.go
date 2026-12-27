// 一跳到家（HopHome）：远程自己的电脑，不用账号，也不用搭服务器
package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"
	"rsc.io/qr"

	"github.com/lyibai/hophome/internal/desk"
	"github.com/lyibai/hophome/internal/host"
	"github.com/lyibai/hophome/internal/roster"
	"github.com/lyibai/hophome/internal/say"
)

var (
	Version = "dev"
	Asset   = "" // 发布时的文件名，更新时据此下载同一种
)

const usage = `一跳到家（HopHome） %s

在要被远程的电脑上：
  hophome setup -relay https://中继地址   设置中继和操作界面的网址
  hophome install                         装好，以后登录这台电脑就自动运行
  hophome uninstall                       停止并移除（-purge 连同配对记录）
  hophome run                             只在这个窗口里运行
  hophome pair [-view]                    再配对一台设备（-view 只能看，不能操作）
  hophome devices                         已配对的设备
  hophome allow <编号> <权限>             改权限：view control files no-files shell no-shell
                                          clip no-clip bridge no-bridge
  hophome remove <编号>                   移除一台设备，正在进行的远程会马上断开
  hophome log [-clear]                    连接记录，只存在这台电脑上
  hophome check                           连不上时用：逐项检查，说出哪里不对
  hophome help                            临时让别人帮忙：每次都要你同意，用完不留下任何权限
  hophome update                          更新，会核对签名

从这台电脑去远程别的电脑：
  hophome open                            打开操作界面。界面就在程序里，不用经过任何网站

在服务器上：
  hophome relay -domain 你的域名          运行中继，自动申请证书
  hophome relay -ip 你的公网地址          没有域名也可以

各命令的参数：hophome <命令> -h
`

func main() {
	log.SetFlags(log.Ltime)
	d, _ := os.UserConfigDir()
	if v := os.Getenv("HOPHOME_DIR"); v != "" {
		d = v
	} else {
		d = filepath.Join(d, "hophome")
	}
	s := systemDir()
	if s != "" { // 装成了 Windows 系统服务
		d = s
	}
	st := &host.Store{Dir: d, Sealed: s != ""}
	desk.Keep(d)
	code := 0
	desk.Main(func() {
		var err error
		if len(os.Args) > 1 {
			err = run(os.Args[1], os.Args[2:], st)
		} else if term.IsTerminal(int(os.Stdin.Fd())) {
			err = menu(st)
		} else {
			fmt.Print(say.F(usage, Version))
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			fmt.Fprintln(os.Stderr, say.T("出错了")+": "+say.Err(err))
			code = 1
			if len(os.Args) < 2 {
				ask(say.T("按回车关闭"))
			}
		}
		os.Exit(code)
	})
}

var stdin = bufio.NewReader(os.Stdin)

func ask(q string) string {
	fmt.Print(q + " ")
	s, _ := stdin.ReadString('\n')
	return strings.TrimSpace(s)
}

// menu 双击打开时的简单菜单，不用记命令
func menu(st *host.Store) error {
	fmt.Print(say.F("一跳到家（HopHome） %s\n\n  1  装在这台电脑上，以后随时远程它\n  2  临时让别人帮忙，用完不留下任何权限\n  3  再配对一台设备\n  4  已配对的设备\n  5  从这台电脑上移除\n  6  连不上，检查一下\n  7  从这台电脑去远程别的电脑\n\n", Version))
	switch ask(say.T("输入数字后按回车：")) {
	case "1":
		if err := ready(st); err != nil {
			return err
		}
		if err := run("install", nil, st); err != nil {
			return err
		}
	case "2":
		if err := ready(st); err != nil {
			return err
		}
		return run("help", nil, st)
	case "3":
		if err := run("pair", nil, st); err != nil {
			return err
		}
	case "4":
		if err := run("devices", nil, st); err != nil {
			return err
		}
	case "5":
		if err := run("uninstall", nil, st); err != nil {
			return err
		}
	case "6":
		if err := run("check", nil, st); err != nil {
			fmt.Println(say.Err(err))
		}
	case "7":
		return run("open", nil, st)
	default:
		return nil
	}
	ask(say.T("按回车关闭"))
	return nil
}

// ready 还没有中继时问一下
func ready(st *host.Store) error {
	if c, err := st.Load(); (err == nil && (len(c.Relays) > 0 || len(c.Lists) > 0)) || len(roster.Default()) > 0 {
		return run("setup", nil, st)
	}
	for {
		r := ask(say.T("中继地址（https:// 开头，向提供中继的人要）："))
		if r == "" {
			return errors.New("请用 -relay 指定至少一台中继")
		}
		err := run("setup", []string{"-relay", r}, st)
		if err == nil {
			return nil
		}
		fmt.Println(say.Err(err)) // 多半是打错了，再问一次
	}
}

func run(cmd string, args []string, st *host.Store) error {
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch cmd {
	case "helper":
		return runHelper(ctx)
	case "service":
		return runService()
	case "open", "relay", "list", "release", "version", "-version", "--version", "-h", "-help", "--help":
	default:
		if err := needAdmin(); err != nil {
			return err
		}
	}
	switch cmd {
	case "setup":
		return setup(fs, args, st)
	case "run":
		bg := fs.Bool("background", false, say.T("在后台运行，记录写进文件"))
		fs.Parse(args)
		if *bg {
			background(st)
		}
		free, err := single(st)
		if err != nil {
			return err
		}
		defer free()
		c, err := st.Load()
		if err != nil {
			return errors.New("还没有设置，请先运行：hophome setup")
		}
		if m := desk.Access(*bg); len(m) > 0 {
			log.Print(say.F("还缺系统授权：%s。请在「系统设置 → 隐私与安全性」里允许 HopHome，然后重新运行", strings.Join(m, "、")))
		}
		if yes, granted, err := desk.Wayland(); err != nil {
			log.Print(say.Err(err))
		} else if yes && !granted {
			log.Print(say.T(consent))
			go func() {
				if err := desk.Permit(ctx); err != nil && ctx.Err() == nil {
					log.Print(say.Err(err))
				}
			}()
		}
		h := host.New(st)
		if len(c.Devices) == 0 && !*bg {
			go func() {
				if err := invite(ctx, st, false); err != nil {
					log.Print(say.Err(err))
				}
			}()
		}
		return h.Run(ctx)
	case "install":
		sys := fs.Bool("system", false, say.T("装成 Windows 系统服务，锁屏、登录界面和管理员确认窗口也能操作；要用管理员身份运行"))
		from := fs.String("from", "", say.T("和 -system 一起用：从哪个目录搬原来的设置。换了管理员账号运行时才需要"))
		fs.Parse(args)
		if *sys {
			if err := installSystem(ctx, st, *from); err != nil {
				return err
			}
			n := &host.Store{Dir: systemDir(), Sealed: true}
			c, err := n.Load()
			if err != nil {
				return err
			}
			fmt.Println(say.T("已装成系统服务并开始运行，开机就能连上，不用先登录。以后查看设备、配对和改设置，都要用管理员身份运行"))
			if len(c.Devices) == 0 {
				return invite(ctx, n, false)
			}
			fmt.Println(say.T("下面这些设备能操作这台电脑，包括替人点管理员确认窗口。不认识的请马上用 hophome remove 移除："))
			return run("devices", nil, n)
		}
		if systemDir() != "" {
			return errors.New("已经装成系统服务了。想换回普通方式，请先运行：hophome uninstall")
		}
		c, err := st.Load()
		if err != nil {
			return errors.New("还没有设置，请先运行：hophome setup")
		}
		if b, w := desktopProblems(); runtime.GOOS == "linux" {
			for _, x := range append(b, w...) {
				fmt.Println("! " + x)
			}
		}
		if yes, granted, err := desk.Wayland(); yes && !granted && err == nil {
			fmt.Println(say.T(consent))
		}
		p, err := install(st)
		if err != nil {
			return err
		}
		fmt.Println(say.F("已装好并开始运行，以后登录这台电脑就会自动运行。\n程序在：%s", p))
		if runtime.GOOS == "windows" {
			fmt.Println(say.T("锁屏和管理员确认窗口暂时操作不了。需要的话，用管理员身份运行：hophome install -system"))
		}
		if len(c.Devices) == 0 {
			return invite(ctx, st, false)
		}
	case "uninstall":
		purge := fs.Bool("purge", false, say.T("连同身份、配对记录和连接记录一起删除"))
		fs.Parse(args)
		if systemDir() != "" {
			if err := uninstallSystem(*purge); err != nil {
				return err
			}
			fmt.Println(say.T("已移除"))
			return nil
		}
		if err := uninstall(st); err != nil {
			return err
		}
		if *purge {
			if err := os.RemoveAll(st.Dir); err != nil {
				return err
			}
		}
		fmt.Println(say.T("已移除"))
	case "pair":
		view := fs.Bool("view", false, say.T("这台设备只能看，不能操作"))
		fs.Parse(args)
		return invite(ctx, st, *view)
	case "devices":
		fs.Parse(args)
		c, err := st.Load()
		if err != nil {
			return err
		}
		if len(c.Devices) == 0 {
			fmt.Println(say.T("还没有配对任何设备。运行 hophome pair 显示二维码。"))
		}
		for _, d := range c.Devices {
			p := []string{}
			for _, x := range []struct {
				no bool
				s  string
			}{{d.ViewOnly, "可以操作"}, {d.NoClip || d.ViewOnly, "剪贴板"}, {d.NoFiles || d.ViewOnly, "文件"}, {d.NoShell || d.ViewOnly, "终端"}, {!d.Bridge, "借网络中转"}} {
				if !x.no {
					p = append(p, say.T(x.s))
				}
			}
			if d.ViewOnly {
				p = append([]string{say.T("只能看")}, p...)
			}
			fmt.Println(say.F("%s  %s  %s  %s 配对", d.ID(), d.Name, strings.Join(p, "/"), d.Added.Local().Format("02/01/2006 15:04")))
		}
	case "allow":
		fs.Parse(args)
		return allow(st, fs.Args())
	case "remove":
		fs.Parse(args)
		if fs.NArg() != 1 {
			return errors.New("用法：hophome remove <编号>")
		}
		if err := st.Remove(fs.Arg(0)); err != nil {
			return err
		}
		fmt.Println(say.T("已移除"))
	case "log":
		clear := fs.Bool("clear", false, say.T("清除连接记录"))
		fs.Parse(args)
		if *clear {
			return st.ClearRecords()
		}
		for _, r := range st.Records() {
			fmt.Printf("%s  %s  %s (%s)\n", r.At.Local().Format("02/01/2006 15:04:05"), say.Line(r.What), r.Name, r.Device)
		}
	case "check":
		fs.Parse(args)
		return check(ctx, st)
	case "help":
		return assist(ctx, fs, args, st)
	case "open":
		port := fs.Int("port", uiPort, say.T("本机的端口；换了就要重新配对"))
		quiet := fs.Bool("no-browser", false, say.T("只提供网页，不自动打开浏览器"))
		fs.Parse(args)
		return openUI(ctx, *port, !*quiet)
	case "update":
		return update(ctx, fs, args)
	case "id":
		c, err := st.Load()
		if err != nil {
			return err
		}
		fmt.Println(c.Mailbox())
	case "relay":
		return relayCmd(ctx, fs, args)
	case "list":
		return listCmd(ctx, args)
	case "release":
		return releaseCmd(args)
	case "version", "-version", "--version":
		fmt.Println(Version)
	case "-h", "-help", "--help":
		fmt.Print(say.F(usage, Version))
	default:
		fmt.Print(say.F(usage, Version))
		return errors.New(say.F("没有这个命令：%s", cmd))
	}
	return nil
}

const consent = "屏幕上会出现系统的授权窗口。请选好要远程的屏幕，打开「允许远程交互」，再点「共享」。只要同意一次"

func setup(fs *flag.FlagSet, args []string, st *host.Store) error {
	rs := fs.String("relay", "", say.T("中继地址，多个用逗号分开。填了就只用这些，不用名单；填 none 改回用名单"))
	list := fs.String("list", "", say.T("中继名单，写成 网址#公钥，多个用逗号分开；填 none 改回软件自带的"))
	page := fs.String("page", "", say.T("操作界面的网址"))
	stun := fs.String("stun", "", say.T("帮忙查出公网地址的 STUN 服务器，多个用逗号分开；不填就用中继自带的"))
	name := fs.String("name", "", say.T("这台电脑的名字"))
	vouch := fs.String("vouch", "", say.T("贡献凭证，在自己的中继上用 hophome relay vouch 生成"))
	port := fs.Int("port", -1, say.T("固定用这个 UDP 端口，并请路由器临时打开它，更容易直连；0 是不用"))
	fs.Parse(args)
	// 常有人只抄域名，补上 https://
	full := func(s string) string {
		if s = strings.TrimRight(strings.TrimSpace(s), "/"); s != "" && !strings.Contains(s, "://") {
			s = "https://" + s
		}
		return s
	}
	h, _ := os.Hostname()
	if _, err := st.Init(h); err != nil {
		return err
	}
	err := st.Edit(func(c *host.Config) error {
		if *rs == "none" {
			if c.Relays, c.STUN = []string{}, nil; c.Page != "" && len(roster.Default()) > 0 {
				c.Page = ""
			}
		} else if *rs != "" {
			c.Relays, c.STUN = nil, nil
			for _, r := range strings.Split(*rs, ",") {
				u, err := url.Parse(full(r))
				if err != nil || u.Host == "" || (u.Scheme != "https" && !roster.Local(u.Hostname())) {
					return errors.New(say.F("中继地址要以 https:// 开头：%s", r))
				}
				c.Relays = append(c.Relays, u.String())
			}
			c.Page = c.Relays[0]
			if *page == "" {
				c.Page = serving(c.Relays)
			}
		}
		if *list == "none" {
			c.Lists = nil
		} else if *list != "" {
			c.Lists = nil
			for _, l := range strings.Split(*list, ",") {
				s, err := source(l)
				if err != nil {
					return err
				}
				c.Lists = append(c.Lists, s)
			}
		}
		if *page != "" {
			u, err := url.Parse(full(*page))
			if err != nil || u.Host == "" || (u.Scheme != "https" && !roster.Local(u.Hostname())) {
				return errors.New(say.F("网址要以 https:// 开头：%s", *page))
			}
			c.Page = u.String()
		}
		if *stun != "" {
			c.STUN = strings.Split(*stun, ",")
		}
		if *name != "" {
			c.Name = *name
		}
		if *vouch != "" {
			if roster.Vouched(*vouch, c.Mailbox()) == nil {
				return errors.New("凭证不对，或不是给这台电脑的")
			}
			c.Vouch = *vouch
		}
		if *port >= 0 {
			if *port > 65535 || (*port > 0 && *port < 1024) {
				return errors.New("端口要在 1024 到 65535 之间")
			}
			c.Port = *port
		}
		if c.Page == "" {
			c.Page = roster.Page
		}
		if len(c.Relays) == 0 && len(c.Sources()) == 0 {
			return errors.New("请用 -relay 指定至少一台中继")
		}
		if c.Page == "" {
			return errors.New("请用 -page 指定操作界面的网址")
		}
		where := strings.Join(c.Relays, ", ")
		for _, l := range c.Sources() {
			where = strings.TrimPrefix(where+", ", ", ") + say.F("名单「%s」", l.Name)
		}
		fmt.Println(say.F("已保存。电脑名：%s\n中继：%s\n操作界面：%s", c.Name, where, c.Page))
		return nil
	})
	if c, e := st.Load(); err == nil && e == nil && (*rs != "" || *page != "") {
		if e := webpage(context.Background(), c.Page); e != nil {
			fmt.Println("! " + say.F("操作界面 %s：%s", c.Page, say.Err(e)))
		}
	}
	return err
}

// serving 分享的中继不提供操作界面，所以挑第一台真的提供的；都不行就先用第一台
func serving(relays []string) string {
	for _, r := range relays {
		if webpage(context.Background(), r) == nil {
			return r
		}
	}
	return relays[0]
}

// source 网址#公钥
func source(s string) (roster.Source, error) {
	u, k, _ := strings.Cut(strings.TrimSpace(s), "#")
	key, err := base64.RawURLEncoding.DecodeString(k)
	p, e := url.Parse(u)
	if err != nil || len(key) != 32 || e != nil || p.Host == "" || (p.Scheme != "https" && !roster.Local(p.Hostname())) {
		return roster.Source{}, errors.New(say.F("名单要写成 https://网址#公钥：%s", s))
	}
	return roster.Source{Name: p.Host, URLs: []string{u}, Key: key}, nil
}

func allow(st *host.Store, a []string) error {
	what := []string{"view", "control", "files", "no-files", "shell", "no-shell", "clip", "no-clip", "bridge", "no-bridge"}
	if len(a) < 2 || slices.ContainsFunc(a[1:], func(x string) bool { return !slices.Contains(what, x) }) {
		return errors.New(say.F("用法：hophome allow <编号> %s", strings.Join(what, "|")))
	}
	return st.Edit(func(c *host.Config) error {
		i := slices.IndexFunc(c.Devices, func(d host.Device) bool { return d.ID() == a[0] })
		if i < 0 {
			return errors.New("没有这个编号的设备")
		}
		d := &c.Devices[i]
		for _, x := range a[1:] {
			on := !strings.HasPrefix(x, "no-")
			switch strings.TrimPrefix(x, "no-") {
			case "view":
				d.ViewOnly = true
			case "control":
				d.ViewOnly = false
			case "files":
				d.NoFiles = !on
			case "shell":
				d.NoShell = !on
			case "clip":
				d.NoClip = !on
			case "bridge":
				d.Bridge = on
			}
		}
		fmt.Println(say.T("已修改，正在进行的连接会断开"))
		return nil
	})
}

// invite 显示二维码。用名单时要先等后台挑好中继，链接里才写得进去
func invite(ctx context.Context, st *host.Store, view bool) error {
	for i := 0; ; i++ {
		c, err := st.Load()
		if err != nil {
			return errors.New("还没有设置，请先运行：hophome setup")
		}
		if len(c.At()) > 0 {
			break
		}
		if i == 0 {
			fmt.Println(say.T("正在挑选中继…"))
		}
		if i == 60 {
			return errors.New("还没有挑到中继。请确认 HopHome 正在运行，并且能上网")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	c, err := st.NewInvite(view, 10*time.Minute)
	if err != nil {
		return err
	}
	if err := show(c.Link()); err != nil {
		return err
	}
	fmt.Println(say.T("只能用一次，10 分钟内有效。不要发给别人：拿到它的人就能连上这台电脑。") + "\n")
	return nil
}

func show(l string) error {
	q, err := qr.Encode(l, qr.L)
	if err != nil {
		return err
	}
	fmt.Println(draw(q))
	fmt.Print(say.F("用手机扫码，或在另一台电脑的浏览器里打开：\n\n%s\n\n", l))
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

// assist 临时协助：用一个临时身份，对方连进来要当面同意，结束后身份就丢掉
func assist(ctx context.Context, fs *flag.FlagSet, args []string, st *host.Store) error {
	fs.Parse(args)
	c, err := st.Load()
	if err != nil {
		return errors.New("还没有设置，请先运行：hophome setup")
	}
	dir, err := os.MkdirTemp("", "hophome-help-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	t := &host.Store{Dir: dir}
	if _, err = t.Init(c.Name); err != nil {
		return err
	}
	if err = t.Edit(func(n *host.Config) error {
		n.Relays, n.Lists, n.Page, n.STUN, n.Temp = c.Relays, c.Lists, c.Page, c.STUN, true
		return nil
	}); err != nil {
		return err
	}
	if m := desk.Access(true); len(m) > 0 {
		return errors.New(say.F("还缺系统授权：%s", strings.Join(m, "、")))
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	h := host.New(t)
	begun := make(chan struct{})
	h.Ask = func(name string) bool {
		close(begun) // 口令只能用一次，所以只会问一次
		go h.Notify("HopHome", say.F("「%s」想帮你操作这台电脑，请回到 HopHome 的窗口确认", name), true)
		ok := strings.EqualFold(ask(say.F("\n「%s」想看到并操作这台电脑。确定是你认识的人吗？同意请输入 y：", name)), "y")
		if !ok {
			stop(errors.New("没有同意，已经结束"))
		}
		return ok
	}
	d := h.Desktop
	h.Desktop = func(c context.Context, s desk.Conn, o desk.Opts) {
		fmt.Println(say.T("对方已经连上。随时可以按 Ctrl+C 或关掉这个窗口来结束。"))
		d(c, s, o)
		stop(errors.New("协助已经结束，对方不能再连进来"))
	}
	go func() {
		if err := invite(ctx, t, false); err != nil {
			stop(err)
			return
		}
		fmt.Println(say.T("把上面的链接发给帮你的人。对方连进来时，这里会再问你一次。"))
		select {
		case <-begun:
		case <-ctx.Done():
		case <-time.After(10 * time.Minute):
			stop(errors.New("10 分钟没有人连进来，已经结束"))
		}
	}()
	err = h.Run(ctx)
	if e := context.Cause(ctx); e != nil && !errors.Is(e, context.Canceled) {
		fmt.Println(say.Err(e))
		return nil
	}
	return err
}
