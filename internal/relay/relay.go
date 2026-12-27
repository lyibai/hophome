// Package relay 中继：帮两台设备找到对方，并在它们连不通时转发密文。
//
// 中继不认识用户，也没有任何能解开内容的密钥。它看到的是：随机编号、双方的 IP、是否在线、连接时间和流量大小。
package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/time/rate"

	"github.com/lyibai/hophome/internal/roster"
)

const (
	maxFrame = 64 << 10
	register = "hophome-relay-v1"
)

// Limits 每一项都有上限，防止被人当成免费的流量通道
type Limits struct {
	PerIP    int           // 同一来源同时的连接数
	Sessions int           // 同时转发的会话数
	Hosts    int           // 同时挂号的设备数
	Rate     int           // 每个会话每个方向的字节/秒
	Idle     time.Duration // 多久没有数据就断开

	// 下面几项只管别人的会话，自己的电脑不受影响。0 是不限
	Each  int   // 同一台电脑、同一来源同时的会话数
	Total int   // 所有会话合计的字节/秒
	Month int64 // 每月转发的字节数
	From  int   // 只在 From 点到 To 点之间帮别人转发，本机时间；两个相等就是全天
	To    int
}

var Default = Limits{PerIP: 32, Sessions: 200, Hosts: 2000, Rate: 4 << 20, Idle: time.Minute, Each: 8}

type Relay struct {
	Limits  Limits
	Proxy   bool                  // 前面有反向代理，来源取自 X-Forwarded-For 的最后一个
	Key     []byte                // 这台中继主人的公钥。凭证由它签发的电脑算「自己的」
	Private bool                  // 只给自己的电脑用
	Friends func(key []byte) bool // 这个公钥是不是其他贡献者
	Seed    ed25519.PrivateKey    // 主人的私钥，去别的中继时证明自己是谁
	Peers   func(url string) bool // 可以接力去哪些中继；为空就不接力
	Info    map[string]any        // 附在公开状态里的内容，比如版本

	all   *rate.Limiter
	each  map[string]int
	mu    sync.Mutex
	hosts map[string]*host
	waits map[string]chan peer
	ips   map[string]int
	seen  map[string]time.Time // 每台设备第一次来挂号的时间，只在内存里
	live  int
	bytes atomic.Int64
	month atomic.Int64
}

const ( // 主人是谁，决定繁忙时谁先用
	stranger = iota
	friend
	own
)

type host struct {
	ws   *websocket.Conn
	stop context.CancelFunc
	rank int
}

// 刚来不久的设备额度低一些，免得有人不停换身份来占位子
const (
	fresh    = time.Hour // 来了这么久就不算新
	freshMax = 6         // 新设备同时的会话数：够两台设备各开画面、文件和终端
	seenMax  = 50_000
)

func New(l Limits) *Relay {
	r := &Relay{Limits: l, all: rate.NewLimiter(rate.Inf, 0), each: map[string]int{}, hosts: map[string]*host{}, waits: map[string]chan peer{}, ips: map[string]int{}, seen: map[string]time.Time{}}
	if l.Total > 0 {
		r.all = rate.NewLimiter(rate.Limit(l.Total), max(l.Total/4, 4*maxFrame))
	}
	return r
}

// Month 本月已经替别人转发的字节数，由调用方定期存下来，换月时清零
func (r *Relay) Month() int64     { return r.month.Load() }
func (r *Relay) SetMonth(n int64) { r.month.Store(n) }

// Open 现在是不是还在帮别人转发
func (r *Relay) Open() bool {
	if r.Private || (r.Limits.Month > 0 && r.Month() >= r.Limits.Month) {
		return false
	}
	h := time.Now().Hour()
	switch f, t := r.Limits.From, r.Limits.To; {
	case f == t:
		return true
	case f < t:
		return h >= f && h < t
	default: // 跨过半夜
		return h >= f || h < t
	}
}

// ID 设备在中继上的随机编号，由它专门用来挂号的公钥算出；和加密用的长期公钥无关，中继没法对上号
func ID(pub ed25519.PublicKey) string {
	h := sha256.Sum256(pub)
	return base64.RawURLEncoding.EncodeToString(h[:16])
}

// Proof 挂号时要签的内容。带上中继的主机名，恶意中继就不能拿去别的中继上冒充
func Proof(hostname, nonce string) []byte { return []byte(register + "|" + hostname + "|" + nonce) }

func token() string {
	b := make([]byte, 16)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (r *Relay) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /v1/host", r.guard(r.host))
	m.HandleFunc("GET /v1/join/{c}", r.guard(r.join))
	m.HandleFunc("GET /v1/to/{id}", r.guard(r.to))
	m.HandleFunc("GET /v1/up/{id}", func(w http.ResponseWriter, q *http.Request) { // 知道编号的人本来就能敲门试出来；这样问不会惊动电脑
		r.mu.Lock()
		up := r.hosts[q.PathValue("id")] != nil
		r.mu.Unlock()
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(map[string]bool{"up": up})
	})
	m.HandleFunc("GET /v1/status", func(w http.ResponseWriter, _ *http.Request) { // 只有总数，没有任何设备或来源
		r.mu.Lock()
		o := map[string]any{"hosts": len(r.hosts), "sessions": r.live, "bytes": r.bytes.Load(), "open": r.Open(), "hop": r.Peers != nil && !r.Private}
		for k, v := range r.Info {
			o[k] = v
		}
		r.mu.Unlock()
		w.Header().Set("Access-Control-Allow-Origin", "*")
		json.NewEncoder(w).Encode(o)
	})
	return m
}

func (r *Relay) ip(q *http.Request) string {
	if f := q.Header.Values("X-Forwarded-For"); r.Proxy && len(f) > 0 {
		l := strings.Split(f[len(f)-1], ",")
		return strings.TrimSpace(l[len(l)-1])
	}
	h, _, _ := net.SplitHostPort(q.RemoteAddr)
	if a := net.ParseIP(h); a != nil && a.To4() == nil { // 一户通常有一整段 IPv6
		return a.Mask(net.CIDRMask(64, 128)).String()
	}
	return h
}

func (r *Relay) guard(f func(http.ResponseWriter, *http.Request, *websocket.Conn)) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		ip := r.ip(q)
		r.mu.Lock()
		if r.ips[ip] >= r.Limits.PerIP && !r.passed(q) {
			r.mu.Unlock()
			http.Error(w, "too many connections", http.StatusTooManyRequests)
			return
		}
		r.ips[ip]++
		r.mu.Unlock()
		defer func() {
			r.mu.Lock()
			if r.ips[ip]--; r.ips[ip] <= 0 {
				delete(r.ips, ip)
			}
			r.mu.Unlock()
		}()
		// 网页可以来自任何地址：中继不用 Cookie，也不信来源，身份全靠端到端的密钥
		ws, err := websocket.Accept(w, q, &websocket.AcceptOptions{InsecureSkipVerify: true, CompressionMode: websocket.CompressionDisabled})
		if err != nil {
			return
		}
		defer ws.CloseNow()
		ws.SetReadLimit(maxFrame)
		f(w, q, ws)
	}
}

func write(ctx context.Context, ws *websocket.Conn, v any) error {
	b, _ := json.Marshal(v)
	c, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	return ws.Write(c, websocket.MessageText, b)
}

// host 设备挂号：证明自己有私钥，然后等人来敲门
func (r *Relay) host(_ http.ResponseWriter, q *http.Request, ws *websocket.Conn) {
	ctx, stop := context.WithCancel(q.Context())
	defer stop()
	nonce := token()
	if write(ctx, ws, map[string]string{"nonce": nonce}) != nil {
		return
	}
	c, done := context.WithTimeout(ctx, 10*time.Second)
	_, b, err := ws.Read(c)
	done()
	var m struct {
		K, S []byte
		V    string // 贡献凭证，没有就空着
	}
	if err != nil || json.Unmarshal(b, &m) != nil || len(m.K) != ed25519.PublicKeySize || !ed25519.Verify(m.K, Proof(q.Host, nonce), m.S) {
		ws.Close(4401, "bad proof")
		return
	}
	id := ID(m.K)
	h := &host{ws: ws, stop: stop, rank: r.rank(m.V, id)}
	if r.Private && h.rank != own {
		ws.Close(4403, "private")
		return
	}
	r.mu.Lock()
	old := r.hosts[id]
	if old == nil && len(r.hosts) >= r.Limits.Hosts {
		r.mu.Unlock()
		ws.Close(4429, "full")
		return
	}
	r.hosts[id] = h
	if len(r.seen) >= seenMax { // 装满了，忘掉已经不在线的
		for k := range r.seen {
			if r.hosts[k] == nil {
				delete(r.seen, k)
			}
		}
	}
	if r.seen[id].IsZero() {
		r.seen[id] = time.Now()
	}
	r.mu.Unlock()
	if old != nil {
		old.stop() // 同一台设备重新连上了
	}
	defer func() {
		r.mu.Lock()
		if r.hosts[id] == h {
			delete(r.hosts, id)
		}
		r.mu.Unlock()
	}()
	if write(ctx, ws, map[string]string{"t": "ok", "id": id}) != nil {
		return
	}
	go func() {
		for ctx.Err() == nil {
			time.Sleep(25 * time.Second)
			c, done := context.WithTimeout(ctx, 15*time.Second)
			err := ws.Ping(c)
			done()
			if err != nil {
				stop()
			}
		}
	}()
	for {
		if _, _, err := ws.Read(ctx); err != nil {
			return
		}
	}
}

func (r *Relay) rank(v, id string) int {
	return r.rankKey(roster.Vouched(v, id))
}

func (r *Relay) rankKey(k []byte) int {
	switch {
	case k == nil:
	case bytes.Equal(k, r.Key):
		return own
	case r.Friends != nil && r.Friends(k):
		return friend
	}
	return stranger
}

// admit 能不能再接一个会话，持锁调用。快满时先让贡献者用，最后几个留给自己
func (r *Relay) admit(h *host, id, ip string) bool {
	most := r.Limits.Sessions
	switch h.rank {
	case own:
		return r.live < most+8
	case stranger:
		most = max(1, most*4/5)
	}
	each := r.Limits.Each
	if h.rank == stranger && id != "" && time.Since(r.seen[id]) < fresh {
		most = max(1, most/2)
		if each == 0 || each > freshMax {
			each = freshMax
		}
	}
	return r.live < most && r.Open() && (each == 0 || r.each["h"+id] < each) && (r.Limits.Each == 0 || ip == "" || r.each["i"+ip] < r.Limits.Each)
}

// to 操作端来找一台设备：敲门，等它连过来，再把两头接上
func (r *Relay) to(_ http.ResponseWriter, q *http.Request, ws *websocket.Conn) {
	c, ch, id, ip := token(), make(chan peer, 1), q.PathValue("id"), r.ip(q)
	if n := q.URL.Query().Get("via"); n != "" {
		r.via(q, ws, n, id, ip)
		return
	}
	if r.passed(q) {
		ip = ""
	}
	r.mu.Lock()
	h := r.hosts[id]
	full := h != nil && !r.admit(h, id, ip)
	if h != nil && !full {
		r.live++
		r.each["h"+id]++
		r.each["i"+ip]++
		r.waits[c] = ch
	}
	r.mu.Unlock()
	switch {
	case h == nil:
		ws.Close(4404, "offline")
		return
	case full:
		ws.Close(4429, "busy")
		return
	}
	defer func() {
		r.leave(id, ip)
		r.mu.Lock()
		delete(r.waits, c)
		r.mu.Unlock()
		select { // 刚好在放弃的同时连过来的
		case p := <-ch:
			close(p.done)
		default:
		}
	}()
	if write(q.Context(), h.ws, map[string]string{"t": "knock", "c": c}) != nil {
		ws.Close(4404, "offline")
		return
	}
	select {
	case p := <-ch:
		r.pipe(q.Context(), ws, p.Conn, h.rank == own)
		close(p.done)
	case <-time.After(10 * time.Second):
		ws.Close(4408, "no answer")
	case <-q.Context().Done():
	}
}

func (r *Relay) join(_ http.ResponseWriter, q *http.Request, ws *websocket.Conn) {
	c := q.PathValue("c")
	r.mu.Lock()
	ch := r.waits[c]
	delete(r.waits, c) // 只能用一次
	p := peer{ws, make(chan struct{})}
	if ch != nil {
		ch <- p
	}
	r.mu.Unlock()
	if ch == nil {
		ws.Close(4404, "gone")
		return
	}
	<-p.done
}

// peer 应门的一方。done 关闭后连接才能释放
type peer struct {
	*websocket.Conn
	done chan struct{}
}

func (r *Relay) pipe(ctx context.Context, a, b *websocket.Conn, mine bool) {
	ctx, cut := context.WithCancel(ctx)
	defer cut()
	end := make(chan error, 2)
	stop := func(err error) { end <- err }
	one := func(from, to *websocket.Conn) {
		var debt time.Duration // 发得太快就歇一会儿
		last := time.Now()
		for {
			c, done := context.WithTimeout(ctx, r.Limits.Idle)
			t, m, err := from.Read(c)
			done()
			if err != nil {
				stop(err)
				return
			}
			if t != websocket.MessageBinary {
				stop(errors.New("not binary"))
				return
			}
			r.bytes.Add(int64(len(m)))
			if !mine {
				r.month.Add(int64(len(m)))
				if r.all.WaitN(ctx, len(m)) != nil {
					stop(ctx.Err())
					return
				}
				if r.Limits.Month > 0 && r.Month() >= r.Limits.Month {
					stop(errors.New("本月额度用完了"))
					return
				}
			}
			c, done = context.WithTimeout(ctx, 20*time.Second)
			err = to.Write(c, t, m)
			done()
			if err != nil {
				stop(err)
				return
			}
			now := time.Now()
			debt = max(0, debt-now.Sub(last)) + time.Duration(float64(len(m))/float64(r.Limits.Rate)*1e9)
			if last = now; debt > 250*time.Millisecond {
				time.Sleep(debt - 200*time.Millisecond)
			}
		}
	}
	go one(a, b)
	go one(b, a)
	err := <-end
	code, why := websocket.StatusCode(4000), "peer left"
	if c := websocket.CloseStatus(err); c >= 4400 && c < 4500 { // 接力时，把后一台说的原因带回去
		code, why = c, "relayed"
	}
	// 先说明原因再断开：直接取消的话，对方只会看到连接突然没了
	var g sync.WaitGroup
	for _, ws := range []*websocket.Conn{a, b} {
		g.Go(func() { ws.Close(code, why) })
	}
	g.Wait()
}
