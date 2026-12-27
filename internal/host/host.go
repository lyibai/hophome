package host

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/coder/websocket"

	"github.com/lyibai/hophome/internal/desk"
	"github.com/lyibai/hophome/internal/e2e"
	"github.com/lyibai/hophome/internal/link"
	"github.com/lyibai/hophome/internal/relay"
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
	Desktop func(context.Context, desk.Conn, desk.Opts) // 测试时可以换掉
	Notify  func(title, msg string)

	mu   sync.Mutex
	live map[*link.Session]Device
	door chan struct{} // 同时应门的数量，防止有人不停敲门拖垮这台电脑
}

func New(s *Store) *Host {
	return &Host{Store: s, Desktop: desk.Run, Notify: desk.Notify, live: map[*link.Session]Device{}, door: make(chan struct{}, 32)}
}

// Run 在每台中继上挂号，直到 ctx 结束
func (h *Host) Run(ctx context.Context) error {
	c, err := h.Store.Load()
	if err != nil {
		return err
	}
	if len(c.Relays) == 0 {
		return errors.New("还没有设置中继，请先运行：hophome setup")
	}
	var wg sync.WaitGroup
	for _, r := range c.Relays {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for back := time.Second; ctx.Err() == nil; back = min(back*2, 30*time.Second) {
				t := time.Now()
				err := h.serve(ctx, r)
				if ctx.Err() != nil {
					return
				}
				log.Printf("和中继 %s 断开：%v", r, err)
				if time.Since(t) > time.Minute {
					back = time.Second
				}
				select {
				case <-ctx.Done():
				case <-time.After(back):
				}
			}
		}()
	}
	go h.watch(ctx)
	wg.Wait()
	return ctx.Err()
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
			if n := c.Find(d.Key); n == nil || n.ViewOnly != d.ViewOnly || n.NoClip != d.NoClip || n.Bridge != d.Bridge {
				s.Close(errors.New("权限已收回或改变"))
			}
		}
		h.mu.Unlock()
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
			b, _ := json.Marshal(map[string][]byte{"K": k.Public().(ed25519.PublicKey), "S": ed25519.Sign(k, relay.Proof(u.Host, m.Nonce))})
			if err := ws.Write(ctx, websocket.MessageText, b); err != nil {
				return err
			}
		case m.T == "ok":
			log.Printf("已连上中继 %s", base)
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
					log.Printf("有一次连接没有成功：%v", err)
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
	if q.Mode == e2e.Connect && dev == nil {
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
		return s.Err()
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
		d = Device{Key: key, Name: clean(name), ViewOnly: c.Invite.ViewOnly, Bridge: true, Added: time.Now()}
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
	h.Store.Log(d, "配对")
	log.Printf("新设备已配对：%s（%s）", d.Name, d.ID())
	h.Notify("一跳到家", "新设备已配对："+d.Name+"。如果不是你操作的，请马上移除它。")
	return &d, nil
}

type signal struct {
	T      string `json:"t"`
	ID     byte   `json:"id,omitempty"`
	Kind   string `json:"kind,omitempty"`
	SDP    string `json:"sdp,omitempty"`
	Offer  string `json:"offer,omitempty"`
	Answer string `json:"answer,omitempty"`
}

func (h *Host) session(ctx context.Context, s *link.Session, d Device, c *Config) error {
	h.mu.Lock()
	h.live[s] = d
	h.mu.Unlock()
	defer func() { h.mu.Lock(); delete(h.live, s); h.mu.Unlock() }()
	start := make(chan struct{}, 1)
	bridges := link.Bridges{ICE: c.STUN}
	defer bridges.Close()
	s.Listen(func(b json.RawMessage) {
		var m signal
		if json.Unmarshal(b, &m) != nil {
			return
		}
		switch m.T {
		case "desktop":
			select {
			case start <- struct{}{}:
			default:
			}
		case "offer": // 直连，或经对方自己的另一台电脑
			if m.ID == 0 || (m.Kind != "direct" && m.Kind != "own") {
				return
			}
			go func() {
				a, err := link.Answer(ctx, s, m.ID, m.Kind, m.SDP, c.STUN)
				if err != nil {
					log.Printf("直连没有成功：%v", err)
					return
				}
				s.Signal(signal{T: "answer", ID: m.ID, SDP: a})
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
	s.Signal(map[string]any{"t": "ready", "name": c.Name, "os": runtime.GOOS, "stun": c.STUN, "view": d.ViewOnly, "bridge": d.Bridge})
	select {
	case <-start:
	case <-s.Done():
		return nil
	}
	h.Store.Log(d, "开始远程桌面")
	log.Printf("%s（%s）正在远程这台电脑", d.Name, d.ID())
	go h.Notify("一跳到家", d.Name+" 正在远程这台电脑")
	h.Desktop(ctx, s, desk.Opts{ViewOnly: d.ViewOnly, NoClip: d.NoClip})
	h.Store.Log(d, "结束远程桌面")
	log.Printf("%s 的远程结束", d.Name)
	return nil
}
