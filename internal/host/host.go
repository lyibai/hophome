package host

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/coder/websocket"

	"github.com/lyibai/hophome/internal/desk"
	"github.com/lyibai/hophome/internal/e2e"
	"github.com/lyibai/hophome/internal/files"
	"github.com/lyibai/hophome/internal/link"
	"github.com/lyibai/hophome/internal/power"
	"github.com/lyibai/hophome/internal/relay"
	"github.com/lyibai/hophome/internal/roster"
	"github.com/lyibai/hophome/internal/shell"

	"github.com/lyibai/hophome/internal/say"
)

func public(seed []byte) ([]byte, error) {
	k, err := ecdh.X25519().NewPrivateKey(seed)
	if err != nil {
		return nil, err
	}
	return k.PublicKey().Bytes(), nil
}

// Host 常驻程序
type Host struct {
	Store   *Store
	Desktop func(context.Context, desk.Conn, desk.Opts) // 测试时可以换掉；装成 Windows 系统服务时，这三样交给别的进程
	Files   func(context.Context, desk.Conn)
	Shell   *shell.Keeper
	Notify  func(title, msg string, urgent bool)
	Ask     func(name string) bool // 临时协助：每次都要当面同意。不为空时，配对过的设备不会被记住

	CanLock func() bool // 离开时能不能替人锁屏
	Lock    func() error
	grace   time.Duration // 掉线后等这么久，没有人再连上才锁屏

	net     *link.Net
	relays  map[string]context.CancelFunc
	tickets map[string]*ticket

	mu   sync.Mutex
	live map[*link.Session]Device
	desk map[int]string // 正在进行的远程桌面，第几次 → 哪台设备
	turn int            // 每次开始远程桌面加一
	door chan struct{}  // 同时应门的数量，防止有人不停敲门拖垮这台电脑
}

// ticket 一个已有的会话，正等着从另一台中继再接一条线路进来
type ticket struct {
	s  *link.Session
	id byte
	at time.Time
}

func New(s *Store) *Host {
	return &Host{Store: s, net: &link.Net{}, relays: map[string]context.CancelFunc{}, tickets: map[string]*ticket{}, Desktop: desk.Run, Files: func(c context.Context, s desk.Conn) { files.Run(c, s) }, Shell: &shell.Keeper{}, Notify: desk.Notify, CanLock: desk.CanLock, Lock: desk.Lock, grace: time.Minute, desk: map[int]string{}, live: map[*link.Session]Device{}, door: make(chan struct{}, 32)}
}

// Run 在几台中继上挂号，直到 ctx 结束。坏一台不影响，配置或名单变了会跟着换
func (h *Host) Run(ctx context.Context) error {
	c, err := h.Store.Load()
	if err != nil {
		return err
	}
	if len(c.Relays) == 0 && len(c.Sources()) == 0 {
		return errors.New("还没有设置中继，请先运行：hophome setup")
	}
	if c.Port > 0 {
		n, err := link.OpenPort(ctx, c.Port)
		if err != nil {
			log.Print(say.F("没能请路由器打开端口，继续用普通方式直连：%s", say.Err(err)))
		}
		if n != nil {
			h.net = n
			defer n.Close()
		}
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	defer h.Shell.Sweep(func(string) bool { return false })
	go h.watch(ctx)
	h.pick(ctx, c)
	for next := time.Now().Add(6 * time.Hour); ; {
		if c, err := h.Store.Load(); err == nil {
			h.keep(ctx, &wg, c.At())
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
		c, err := h.Store.Load()
		if err == nil && (time.Now().After(next) || (len(c.At()) == 0 && time.Now().After(next.Add(-6*time.Hour+time.Minute)))) {
			h.pick(ctx, c)
			next = time.Now().Add(6 * time.Hour)
		}
	}
}

// keep 让正在挂号的中继和 want 一致
func (h *Host) keep(ctx context.Context, wg *sync.WaitGroup, want []string) {
	for r, stop := range h.relays {
		if !slices.Contains(want, r) {
			stop()
			delete(h.relays, r)
		}
	}
	for _, r := range want {
		if h.relays[r] != nil {
			continue
		}
		c, stop := context.WithCancel(ctx)
		h.relays[r] = stop
		wg.Add(1)
		go func() { defer wg.Done(); h.hang(c, r) }()
	}
}

func (h *Host) hang(ctx context.Context, r string) {
	for back := time.Second; ctx.Err() == nil; back = min(back*2, 30*time.Second) {
		t := time.Now()
		err := h.serve(ctx, r)
		if ctx.Err() != nil {
			return
		}
		log.Print(say.F("和中继 %s 断开：%s", r, say.Err(err)))
		if time.Since(t) > time.Minute {
			back = time.Second
		}
		select {
		case <-ctx.Done():
		case <-time.After(back):
		}
	}
}

// Entries 几份名单合在一起
func Entries(ctx context.Context, st *Store, c *Config) (es []roster.Entry) {
	for _, s := range c.Sources() {
		l, err := roster.Fetch(ctx, s, filepath.Join(st.Dir, fmt.Sprintf("list-%x.json", s.Key[:min(4, len(s.Key))])))
		if err != nil {
			log.Print(say.Err(err))
			continue
		}
		for _, e := range l.Relays {
			if !slices.ContainsFunc(es, func(x roster.Entry) bool { return x.URL == e.URL }) {
				es = append(es, e)
			}
		}
	}
	return
}

// pick 从名单里挑中继：两台按规则算，操作端不用问也知道；两台挑最快的
func (h *Host) pick(ctx context.Context, c *Config) {
	if len(c.Relays) > 0 {
		return
	}
	es := Entries(ctx, h.Store, c)
	if len(es) == 0 {
		return
	}
	use := []string{}
	for _, e := range append(roster.ByRule(c.Mailbox(), es, 2), roster.Nearest(ctx, es, 2)...) {
		if !slices.Contains(use, e.URL) {
			use = append(use, e.URL)
		}
	}
	if !slices.Equal(use, c.Using) {
		h.Store.Edit(func(c *Config) error { c.Using = use; return nil })
	}
}

// watch 配置里移除了设备或收紧了权限，正在进行的连接立刻断开
func (h *Host) watch(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
		c, err := h.Store.Load()
		if err != nil {
			continue
		}
		h.mu.Lock()
		for s, d := range h.live {
			if n := c.Find(d.Key); h.Ask == nil && (n == nil || !n.same(d)) {
				s.Close(errors.New("权限已收回或改变"))
			}
		}
		h.mu.Unlock()
		h.Shell.Sweep(func(k string) bool { // 断线后留着的终端也一样
			n := c.Find([]byte(k))
			return h.Ask != nil || (n != nil && !n.ViewOnly && !n.NoShell)
		})
	}
}

// Dial 连接中继的某个接口
func Dial(ctx context.Context, base, path string) (*websocket.Conn, error) {
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	if h := u.Hostname(); u.Scheme != "https" && h != "localhost" && h != "127.0.0.1" && h != "::1" {
		return nil, errors.New("中继地址必须以 https:// 开头")
	}
	c, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	ws, _, err := websocket.Dial(c, "ws"+strings.TrimPrefix(strings.TrimRight(base, "/"), "http")+path, &websocket.DialOptions{HTTPClient: http.DefaultClient, CompressionMode: websocket.CompressionDisabled})
	if err == nil {
		ws.SetReadLimit(64 << 10)
	}
	return ws, err
}

func (h *Host) serve(ctx context.Context, base string) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	ws, err := Dial(ctx, base, "/v1/host")
	if err != nil {
		return err
	}
	defer ws.CloseNow()
	c, err := h.Store.Load()
	if err != nil {
		return err
	}
	u, _ := url.Parse(base)
	for {
		rc, done := context.WithTimeout(ctx, 90*time.Second)
		_, b, err := ws.Read(rc)
		done()
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return errors.New("中继没有响应")
		}
		if err != nil {
			return err
		}
		var m struct{ T, C, Nonce string }
		if json.Unmarshal(b, &m) != nil {
			return errors.New("中继的回复不对")
		}
		switch {
		case m.Nonce != "":
			k := c.Rendezvous()
			b, _ := json.Marshal(map[string]any{"K": []byte(k.Public().(ed25519.PublicKey)), "S": ed25519.Sign(k, relay.Proof(u.Host, m.Nonce)), "V": c.Vouch})
			if err := ws.Write(ctx, websocket.MessageText, b); err != nil {
				return err
			}
		case m.T == "ok":
			log.Print(say.F("已连上中继 %s", base))
			go beat(ctx, ws, stop)
		case m.T == "knock":
			select {
			case h.door <- struct{}{}:
			default:
				continue
			}
			go func() {
				defer func() { <-h.door }()
				if err := h.answer(context.WithoutCancel(ctx), base, m.C); err != nil {
					log.Print(say.F("有一次连接没有成功：%s", say.Err(err)))
				}
			}()
		}
	}
}

func beat(ctx context.Context, ws *websocket.Conn, stop func()) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(20 * time.Second):
		}
		c, done := context.WithTimeout(ctx, 15*time.Second)
		err := ws.Ping(c)
		done()
		if err != nil {
			stop()
			return
		}
	}
}

const joinMore = 0x12 // [0x12][32 字节票]：不是新会话，是给已有的会话再加一条线路

// more 对方从另一台中继再接一条线路进来。票是在加密会话里给的，只能用一次；
// 光有票也没有用，之后每一帧仍要用会话的密钥加密
func (h *Host) more(ctx context.Context, ws *websocket.Conn, key string) error {
	h.mu.Lock()
	t := h.tickets[key]
	delete(h.tickets, key)
	h.mu.Unlock()
	if t == nil || time.Since(t.at) > time.Minute {
		return errUnknown
	}
	recv, gone := t.s.Add(t.id, "relay", link.WS(ctx, ws))
	link.Pump(ctx, ws, recv, gone)
	return nil
}

type hello struct {
	Name string `json:"name"`
}

var errUnknown = errors.New("对方没有配对过，或配对口令已失效")

// answer 有人敲门：先核对身份，再开始会话
func (h *Host) answer(ctx context.Context, base, token string) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	ws, err := Dial(ctx, base, "/v1/join/"+url.PathEscape(token))
	if err != nil {
		return err
	}
	defer ws.CloseNow()
	rc, done := context.WithTimeout(ctx, 10*time.Second)
	_, b, err := ws.Read(rc)
	done()
	if err != nil {
		return err
	}
	if len(b) == 33 && b[0] == joinMore {
		return h.more(ctx, ws, string(b[1:]))
	}
	c, err := h.Store.Load()
	if err != nil {
		return err
	}
	var psk []byte
	if c.Invite != nil && time.Now().Before(c.Invite.Until) {
		psk = c.Invite.Secret
	}
	q, err := e2e.Accept(c.Key(), b, psk)
	if err != nil {
		return errUnknown
	}
	dev := c.Find(q.Peer)
	if q.Mode == e2e.Connect && (dev == nil || h.Ask != nil) {
		return errUnknown // 不告诉对方原因
	}
	pre, _ := json.Marshal(hello{c.Name})
	cr, m, err := q.Reply(pre)
	if err != nil {
		return err
	}
	if err = ws.Write(ctx, websocket.MessageBinary, m); err != nil {
		return err
	}
	s := link.New(ctx, cr, false)
	defer s.Close(nil)
	recv, gone := s.Add(0, "relay", link.WS(ctx, ws))
	go link.Pump(ctx, ws, recv, gone)
	select { // 第一条握手可能是录下来重放的，配对口令也要到这时才证明对方真的有
	case <-s.Proved():
	case <-s.Done():
		return nil // 对方同时试了几台中继，只用最先通的那台
	case <-time.After(10 * time.Second):
		return errors.New("对方没有继续")
	}
	if q.Mode == e2e.Pair {
		var n hello
		json.Unmarshal(q.Payload, &n)
		if dev, err = h.pair(q.Peer, psk, n.Name); err != nil {
			return err
		}
	}
	return h.session(ctx, s, *dev, c)
}

func clean(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s))
	if r := []rune(s); len(r) > 40 {
		s = string(r[:40])
	}
	if s == "" {
		s = "没有名字的设备"
	}
	return s
}

// pair 登记新设备，口令随即作废
func (h *Host) pair(key, psk []byte, name string) (*Device, error) {
	var d Device
	err := h.Store.Edit(func(c *Config) error {
		if c.Invite == nil || !bytes.Equal(c.Invite.Secret, psk) || time.Now().After(c.Invite.Until) {
			return errUnknown
		}
		d = Device{Key: key, Name: clean(name), ViewOnly: c.Invite.ViewOnly, Bridge: h.Ask == nil, Added: time.Now(), Seen: time.Now()}
		if by := c.Invite.By; by != nil {
			now := c.Find(by.Key) // 发出以后又收紧了权限，按现在的算
			if now == nil || now.ViewOnly {
				return errUnknown
			}
			d.NoClip, d.NoFiles, d.NoShell, d.Bridge = now.NoClip, now.NoFiles, now.NoShell, now.Bridge
		}
		if h.Ask != nil { // 临时协助不记住对方，口令同样只能用一次
			c.Invite = nil
			return nil
		}
		if o := c.Find(key); o != nil {
			*o = d
		} else {
			c.Devices = append(c.Devices, d)
		}
		c.Invite = nil
		return nil
	})
	if err != nil {
		return nil, err
	}
	if h.Ask != nil {
		if !h.Ask(d.Name) {
			return nil, errors.New("没有同意这次协助")
		}
		return &d, nil
	}
	h.Store.Log(d, "配对")
	h.mu.Lock()
	for s, x := range h.live { // 正连着的其他设备马上就知道
		if !x.ViewOnly {
			go s.Signal(map[string]any{"t": "news", "new": []any{brief(d, nil)}})
		}
	}
	h.mu.Unlock()
	log.Print(say.F("新设备已配对：%s（%s）", d.Name, d.ID()))
	h.Notify("HopHome", say.F("新设备已配对：%s。如果不是你操作的，请马上移除它。", d.Name), true)
	return &d, nil
}

type signal struct {
	T      string   `json:"t"`
	ID     byte     `json:"id,omitempty"`
	Kind   string   `json:"kind,omitempty"`
	SDP    string   `json:"sdp,omitempty"`
	Offer  string   `json:"offer,omitempty"`
	Answer string   `json:"answer,omitempty"`
	Ticket []byte   `json:"ticket,omitempty"`
	Device string   `json:"device,omitempty"`
	Macs   []string `json:"macs,omitempty"`
	Name   string   `json:"name,omitempty"`
	On     bool     `json:"on,omitempty"`
}

// brief 给已配对的设备看的名单，不含公钥
func brief(d Device, me []byte) map[string]any {
	return map[string]any{"id": d.ID(), "name": d.Name, "view": d.ViewOnly, "added": d.Added.UnixMilli(), "me": bytes.Equal(d.Key, me)}
}

// lock 离开时锁屏。自己断开的马上锁；掉线的等一等，可能马上会自动接上。还有别的设备在看时不锁
func (h *Host) lock(d Device, turn int, now bool) {
	if !now {
		time.Sleep(h.grace)
	}
	h.mu.Lock()
	busy := !now && h.turn != turn
	for _, k := range h.desk {
		busy = busy || k != string(d.Key) // 自己掉线的那次可能还没收尾，不算
	}
	h.mu.Unlock()
	if busy {
		return
	}
	if err := h.Lock(); err != nil {
		log.Print(say.F("没能锁屏：%s", say.Err(err)))
		return
	}
	h.Store.Log(d, "离开后锁屏")
}

func (h *Host) session(ctx context.Context, s *link.Session, d Device, c *Config) error {
	h.mu.Lock()
	h.live[s] = d
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.live, s)
		for k, t := range h.tickets {
			if t.s == s {
				delete(h.tickets, k)
			}
		}
		h.mu.Unlock()
	}()
	var away, bye atomic.Bool
	start := make(chan string, 1)
	stun := c.stun()
	bridges := link.Bridges{ICE: stun, Net: h.net}
	defer bridges.Close()
	s.Listen(func(b json.RawMessage) {
		var m signal
		if json.Unmarshal(b, &m) != nil {
			return
		}
		switch m.T {
		case "desktop", "files", "shell":
			select {
			case start <- m.T:
			default:
			}
		case "join": // 准备从另一台中继再接一条线路
			if m.ID == 0 || len(m.Ticket) != 32 {
				return
			}
			h.mu.Lock()
			if n := 0; true {
				for k, t := range h.tickets {
					if time.Since(t.at) > time.Minute {
						delete(h.tickets, k)
					} else if t.s == s {
						n++
					}
				}
				if n < 4 {
					h.tickets[string(m.Ticket)] = &ticket{s, m.ID, time.Now()}
				}
			}
			h.mu.Unlock()
			s.Signal(signal{T: "join", ID: m.ID})
		case "lock": // 对方要求离开时锁屏
			away.Store(m.On)
		case "bye": // 自己点的断开，不是掉线
			bye.Store(true)
			s.Close(nil)
		case "log":
			if d.ViewOnly || h.Ask != nil {
				return
			}
			rs := h.Store.Records()
			l := []any{}
			for _, x := range rs[max(0, len(rs)-100):] {
				l = append(l, map[string]any{"at": x.At.UnixMilli(), "name": x.Name, "id": x.Device, "what": x.What})
			}
			s.Signal(map[string]any{"t": "log", "list": l})
		case "devices", "remove", "rename": // 丢了一台设备时，用另一台把它移除
			if d.ViewOnly || h.Ask != nil {
				return
			}
			if m.T == "remove" {
				if err := h.Store.Remove(m.Device); err == nil {
					h.Store.Log(d, "移除了设备："+m.Device)
					log.Print(say.F("%s 移除了设备 %s", d.Name, m.Device))
				}
			}
			if m.T == "rename" {
				h.Store.Edit(func(c *Config) error {
					for i := range c.Devices {
						if n := strings.TrimSpace(m.Name); n != "" && c.Devices[i].ID() == m.Device {
							c.Devices[i].Name = clean(n)
						}
					}
					return nil
				})
			}
			n, err := h.Store.Load()
			if err != nil {
				return
			}
			l := []any{}
			for _, x := range n.Devices {
				l = append(l, brief(x, d.Key))
			}
			s.Signal(map[string]any{"t": "devices", "list": l})
		case "invite": // 人不在电脑旁边时，用已配对的设备再加一台
			if d.ViewOnly || h.Ask != nil {
				return
			}
			n, err := h.Store.InviteBy(d.Key, 10*time.Minute)
			if err != nil {
				return
			}
			h.Store.Log(d, "请另一台设备配对")
			s.Signal(map[string]any{"t": "invite", "link": n.Link()})
		case "offer": // 直连，或经对方自己的另一台电脑
			if m.ID == 0 || (m.Kind != "direct" && m.Kind != "own") {
				return
			}
			go func() {
				a, err := h.net.Answer(ctx, s, m.ID, m.Kind, m.SDP, stun)
				if err != nil {
					log.Print(say.F("直连没有成功：%s", say.Err(err)))
					return
				}
				s.Signal(signal{T: "answer", ID: m.ID, SDP: a})
			}()
		case "wake": // 叫醒同一个网络里睡着的另一台
			if d.ViewOnly || !d.Bridge {
				return
			}
			go func() {
				n := power.Wake(m.Macs)
				if n > 0 {
					h.Store.Log(d, "请这台电脑叫醒另一台")
				}
				s.Signal(map[string]any{"t": "woke", "ok": n > 0})
			}()
		case "bridge": // 借这台电脑的网络：只在两头之间转发密文，不能访问这里的内网
			if !d.Bridge || m.ID == 0 {
				s.Signal(signal{T: "nobridge", ID: m.ID})
				return
			}
			go func() {
				a, o, err := bridges.Open(ctx, m.ID, m.SDP)
				if err != nil {
					s.Signal(signal{T: "nobridge", ID: m.ID})
					return
				}
				h.Store.Log(d, "借用网络中转")
				s.Signal(signal{T: "bridge", ID: m.ID, Answer: a, Offer: o})
			}()
		case "bridge2":
			bridges.Finish(m.ID, m.SDP)
		}
	})
	canFiles, canShell := !d.ViewOnly && !d.NoFiles && h.Ask == nil, !d.ViewOnly && !d.NoShell && h.Ask == nil
	r := map[string]any{"t": "ready", "name": c.Name, "os": runtime.GOOS, "stun": stun, "view": d.ViewOnly, "bridge": d.Bridge, "files": canFiles, "shell": canShell, "relays": c.At()}
	if l := c.Sources(); l != nil {
		r["lists"] = l
	}
	if h.Ask == nil && !d.ViewOnly { // 睡着以后，对方可以请同一个网络里的另一台叫醒它
		r["macs"], r["wake"] = power.Macs(), d.Bridge
	}
	mayLock := h.Ask == nil && !d.ViewOnly && h.CanLock()
	r["lock"] = mayLock
	if h.Ask == nil {
		fresh := []any{}
		h.Store.Edit(func(c *Config) error {
			me := c.Find(d.Key)
			if me == nil {
				return errUnknown
			}
			for _, x := range c.Devices {
				if !d.ViewOnly && x.Added.After(me.Seen) && !bytes.Equal(x.Key, d.Key) {
					fresh = append(fresh, brief(x, nil))
				}
			}
			me.Seen = time.Now()
			return nil
		})
		r["new"] = fresh
	}
	s.Signal(r)
	what := ""
	select {
	case what = <-start:
	case <-s.Done():
		return nil
	}
	run, name := map[string]func(){
		"desktop": func() {
			h.Desktop(ctx, s, desk.Opts{ViewOnly: d.ViewOnly, NoClip: d.NoClip || h.Ask != nil, NoSound: h.Ask != nil})
		},
		"files": func() { h.Files(ctx, s) },
		"shell": func() { h.Shell.Run(ctx, s, string(d.Key)) },
	}[what], map[string]string{"desktop": "远程桌面", "files": "文件传输", "shell": "终端"}[what]
	if (what == "files" && !canFiles) || (what == "shell" && !canShell) {
		return errors.New("没有允许这台设备使用" + name)
	}
	h.Store.Log(d, "开始："+name)
	log.Print(say.F("%s（%s）正在远程这台电脑：%s", d.Name, d.ID(), say.T(name)))
	go h.Notify("HopHome", say.F("%s（%s）正在远程这台电脑：%s", d.Name, d.ID(), say.T(name)), false)
	stop := power.Awake(what == "desktop") // 正在用的时候不要自己睡着
	turn := 0
	if what == "desktop" {
		h.mu.Lock()
		h.turn++
		turn = h.turn
		h.desk[turn] = string(d.Key)
		h.mu.Unlock()
	}
	run()
	stop()
	if what == "desktop" {
		h.mu.Lock()
		delete(h.desk, turn)
		h.mu.Unlock()
		if mayLock && away.Load() {
			go h.lock(d, turn, bye.Load())
		}
	}
	h.Store.Log(d, "结束："+name)
	log.Print(say.F("%s 的%s结束", d.Name, say.T(name)))
	return nil
}
