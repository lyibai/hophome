package relay

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/stun/v4"

	"github.com/lyibai/hophome/internal/roster"
)

func start(t *testing.T, l Limits) string {
	t.Helper()
	s := httptest.NewServer(New(l).Handler())
	t.Cleanup(s.Close)
	return s.URL
}

func dial(t *testing.T, u, p string) *websocket.Conn {
	t.Helper()
	ws, _, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(u, "http")+p, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	return ws
}

func read(t *testing.T, ws *websocket.Conn) (map[string]string, error) {
	t.Helper()
	c, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	_, b, err := ws.Read(c)
	m := map[string]string{}
	json.Unmarshal(b, &m)
	return m, err
}

// enrol 挂号；sign 可以换掉签名的主机名
func enrol(t *testing.T, u, sign string) (*websocket.Conn, string, error) {
	t.Helper()
	pub, k, _ := ed25519.GenerateKey(nil)
	ws := dial(t, u, "/v1/host")
	m, err := read(t, ws)
	if err != nil {
		t.Fatal(err)
	}
	if sign == "" {
		sign = strings.TrimPrefix(u, "http://")
	}
	b, _ := json.Marshal(map[string][]byte{"K": pub, "S": ed25519.Sign(k, Proof(sign, m["nonce"]))})
	ws.Write(t.Context(), websocket.MessageText, b)
	_, err = read(t, ws)
	return ws, ID(pub), err
}

func TestProof(t *testing.T) {
	u := start(t, Default)
	if _, _, err := enrol(t, u, "evil.example"); websocket.CloseStatus(err) != 4401 {
		t.Fatal("别的中继转来的签名也认了：", err)
	}
	if _, _, err := enrol(t, u, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := read(t, dial(t, u, "/v1/to/nobody")); websocket.CloseStatus(err) != 4404 {
		t.Fatal(err)
	}
	if _, err := read(t, dial(t, u, "/v1/join/guess")); websocket.CloseStatus(err) != 4404 {
		t.Fatal(err)
	}
}

func TestPipeAndLimits(t *testing.T) {
	l := Default
	l.Sessions, l.PerIP, l.Idle = 1, 5, time.Second
	u := start(t, l)
	h, id, err := enrol(t, u, "")
	if err != nil {
		t.Fatal(err)
	}
	a := dial(t, u, "/v1/to/"+id)
	m, err := read(t, h)
	if err != nil || m["t"] != "knock" {
		t.Fatal(m, err)
	}
	if _, err := read(t, dial(t, u, "/v1/to/"+id)); websocket.CloseStatus(err) != 4429 {
		t.Fatal("超过会话上限没有拒绝：", err)
	}
	b := dial(t, u, "/v1/join/"+m["c"])
	a.Write(t.Context(), websocket.MessageBinary, []byte("x")) // 先确认 b 已经用掉了票，再试第二次
	if _, x, err := b.Read(t.Context()); err != nil || string(x) != "x" {
		t.Fatal(string(x), err)
	}
	if _, err := read(t, dial(t, u, "/v1/join/"+m["c"])); websocket.CloseStatus(err) != 4404 {
		t.Fatal("同一张票用了两次：", err)
	}
	if _, err := read(t, a); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("空闲后没有断开：", err)
	}
	for range 5 {
		if ws, _, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(u, "http")+"/v1/host", nil); err != nil {
			return // 达到同一来源的上限
		} else {
			defer ws.CloseNow()
		}
	}
	t.Fatal("同一来源的连接数没有上限")
}

func TestRate(t *testing.T) {
	l := Default
	l.Rate = 200_000
	u := start(t, l)
	h, id, err := enrol(t, u, "")
	if err != nil {
		t.Fatal(err)
	}
	a := dial(t, u, "/v1/to/"+id)
	m, _ := read(t, h)
	b := dial(t, u, "/v1/join/"+m["c"])
	b.SetReadLimit(1 << 20)
	t0 := time.Now()
	go func() {
		for range 20 {
			a.Write(context.Background(), websocket.MessageBinary, make([]byte, 20_000))
		}
	}()
	for range 20 {
		if _, _, err := b.Read(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(t0); d < 1200*time.Millisecond || d > 4*time.Second {
		t.Fatalf("400 KB 按 200 KB/s 应当用两秒左右，用了 %v", d)
	}
}

func TestSTUN(t *testing.T) {
	c, _ := net.ListenPacket("udp", "127.0.0.1:0")
	addr := c.LocalAddr().String()
	c.Close()
	go STUN(t.Context(), addr)
	time.Sleep(100 * time.Millisecond)
	k, err := net.Dial("udp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	k.Write([]byte("随便什么"))
	q := stun.MustBuild(stun.TransactionID, stun.BindingRequest)
	k.Write(q.Raw)
	k.SetReadDeadline(time.Now().Add(3 * time.Second))
	b := make([]byte, 500)
	n, err := k.Read(b)
	if err != nil {
		t.Fatal(err)
	}
	r := &stun.Message{Raw: b[:n]}
	var x stun.XORMappedAddress
	if err := r.Decode(); err != nil || x.GetFrom(r) != nil || x.Port != k.LocalAddr().(*net.UDPAddr).Port {
		t.Fatal(err, x)
	}
}

// call 操作端来找，返回电脑那边是否听到敲门，或中继拒绝的原因
func call(t *testing.T, u, id string, h *websocket.Conn) websocket.StatusCode {
	t.Helper()
	a := dial(t, u, "/v1/to/"+id)
	got := make(chan websocket.StatusCode, 2)
	c, stop := context.WithTimeout(t.Context(), 2*time.Second)
	defer stop()
	go func() { _, _, err := a.Read(c); got <- websocket.CloseStatus(err) }()
	go func() {
		if _, _, err := h.Read(c); err == nil {
			got <- 0
		}
	}()
	return <-got
}

func serve(t *testing.T, r *Relay) string {
	t.Helper()
	s := httptest.NewServer(r.Handler())
	t.Cleanup(s.Close)
	return s.URL
}

func member(t *testing.T, u string, sign ed25519.PrivateKey) (*websocket.Conn, string, error) {
	t.Helper()
	pub, k, _ := ed25519.GenerateKey(nil)
	ws := dial(t, u, "/v1/host")
	m, _ := read(t, ws)
	b, _ := json.Marshal(map[string]any{"K": []byte(pub), "S": ed25519.Sign(k, Proof(strings.TrimPrefix(u, "http://"), m["nonce"])), "V": roster.Vouch(sign, ID(pub))})
	ws.Write(t.Context(), websocket.MessageText, b)
	_, err := read(t, ws)
	return ws, ID(pub), err
}

func TestShareLimits(t *testing.T) {
	_, mine, _ := ed25519.GenerateKey(nil)
	_, pal, _ := ed25519.GenerateKey(nil)
	_, fake, _ := ed25519.GenerateKey(nil)
	l := Default
	l.Sessions, l.Month = 5, 1000
	r := New(l)
	r.Key = mine.Public().(ed25519.PublicKey)
	r.Friends = func(k []byte) bool { return string(k) == string(pal.Public().(ed25519.PublicKey)) }
	u := serve(t, r)
	sh, sid, _ := enrol(t, u, "")
	ph, pid, _ := member(t, u, pal)
	mh, mid, _ := member(t, u, mine)
	fh, fid, _ := member(t, u, fake)
	r.mu.Lock()
	r.live = 4 // 快满了
	r.mu.Unlock()
	if c := call(t, u, sid, sh); c != 4429 {
		t.Fatal("快满时陌生人应当先让一让：", c)
	}
	if c := call(t, u, fid, fh); c != 4429 {
		t.Fatal("不在名单里的凭证不该有优先：", c)
	}
	if c := call(t, u, pid, ph); c != 0 {
		t.Fatal("贡献者应当优先：", c)
	}
	r.SetMonth(1000)
	r.mu.Lock()
	r.live = 0
	r.mu.Unlock()
	ph, pid, _ = member(t, u, pal)
	if c := call(t, u, pid, ph); c != 4429 {
		t.Fatal("本月额度用完后还在帮别人转发：", c)
	}
	if c := call(t, u, mid, mh); c != 0 {
		t.Fatal("额度不该影响自己的电脑：", c)
	}
}

func TestPrivate(t *testing.T) {
	_, mine, _ := ed25519.GenerateKey(nil)
	r := New(Default)
	r.Key, r.Private = mine.Public().(ed25519.PublicKey), true
	u := serve(t, r)
	if _, _, err := enrol(t, u, ""); websocket.CloseStatus(err) != 4403 {
		t.Fatal("私有中继让陌生人挂号了：", err)
	}
	if _, _, err := member(t, u, mine); err != nil {
		t.Fatal(err)
	}
}

func TestMonthQuotaCutsSession(t *testing.T) {
	l := Default
	l.Month, l.Total = 50_000, 1_000_000
	r := New(l)
	u := serve(t, r)
	h, id, _ := enrol(t, u, "")
	a := dial(t, u, "/v1/to/"+id)
	m, _ := read(t, h)
	b := dial(t, u, "/v1/join/"+m["c"])
	go func() {
		for range 100 {
			a.Write(t.Context(), websocket.MessageBinary, make([]byte, 10_000))
		}
	}()
	n := 0
	for {
		_, x, err := b.Read(t.Context())
		if err != nil {
			break
		}
		n += len(x)
	}
	if n >= 60_000 || r.Month() > 80_000 {
		t.Fatalf("额度 50 KB，却转发了 %d", n)
	}
}

func TestHours(t *testing.T) {
	h := time.Now().Hour()
	for _, x := range []struct {
		from, to int
		open     bool
	}{{0, 0, true}, {h, (h + 1) % 24, true}, {(h + 1) % 24, (h + 2) % 24, false}, {(h + 23) % 24, (h + 2) % 24, true}, {(h + 2) % 24, h, false}} {
		l := Default
		l.From, l.To = x.from, x.to
		if New(l).Open() != x.open {
			t.Errorf("%d 点，时段 %d-%d", h, x.from, x.to)
		}
	}
}

func TestHop(t *testing.T) { // 操作端 - 近的中继 - 电脑挂号的中继
	_, k, _ := ed25519.GenerateKey(nil)
	pub := k.Public().(ed25519.PublicKey)
	l := Default
	l.Each = 2
	far := New(l)
	far.Friends = func(b []byte) bool { return string(b) == string(pub) }
	fu := serve(t, far)
	h, id, err := enrol(t, fu, "")
	if err != nil {
		t.Fatal(err)
	}
	near := New(Default)
	near.Seed = k
	nu := serve(t, near)
	at := func(u, next string) *websocket.Conn { return dial(t, u, "/v1/to/"+id+"?via="+url.QueryEscape(next)) }
	if _, err := read(t, at(nu, fu)); websocket.CloseStatus(err) != 4403 {
		t.Fatal("没有打开接力时应当拒绝：", err)
	}
	near.Peers = func(u string) bool { return u == fu }
	web := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("被用来访问名单以外的地址") }))
	defer web.Close()
	if _, err := read(t, at(nu, web.URL)); websocket.CloseStatus(err) != 4403 {
		t.Fatal(err)
	}
	if _, err := read(t, dial(t, nu, "/v1/to/nobody?via="+url.QueryEscape(fu))); websocket.CloseStatus(err) != 4404 {
		t.Fatal("后一台说的原因没有带回来：", err)
	}
	for i := range 3 { // 后一台不按前一台的地址算上限，仍按电脑算
		a := at(nu, fu)
		if i == 2 {
			if _, err := read(t, a); websocket.CloseStatus(err) != 4429 {
				t.Fatal(err)
			}
			break
		}
		m, err := read(t, h)
		if err != nil {
			t.Fatal(err)
		}
		b := dial(t, fu, "/v1/join/"+m["c"])
		a.Write(t.Context(), websocket.MessageBinary, []byte("去"))
		if _, x, err := b.Read(t.Context()); err != nil || string(x) != "去" {
			t.Fatal(string(x), err)
		}
		b.Write(t.Context(), websocket.MessageBinary, []byte("回"))
		if _, x, err := a.Read(t.Context()); err != nil || string(x) != "回" {
			t.Fatal(string(x), err)
		}
	}
	q := httptest.NewRequest("GET", "http://far.example/v1/to/x", nil)
	for _, x := range []struct {
		host string
		age  time.Duration
		ok   bool
	}{{"far.example", 0, true}, {"other.example", 0, false}, {"far.example", time.Hour, false}} {
		if q.Header.Set(hopHead, pass(k, x.host, time.Now().Add(-x.age))); far.passed(q) != x.ok {
			t.Fatal("中继的身份核对不对：", x)
		}
	}
}

func TestNewDeviceQuota(t *testing.T) {
	r := New(Default)
	u := serve(t, r)
	h, id, err := enrol(t, u, "")
	if err != nil {
		t.Fatal(err)
	}
	for range freshMax {
		if c := call(t, u, id, h); c != 0 {
			t.Fatal(c)
		}
	}
	if a := dial(t, u, "/v1/to/"+id); a != nil {
		if _, err := read(t, a); websocket.CloseStatus(err) != 4429 {
			t.Fatal("新设备的额度没有起作用：", err)
		}
	}
	r.mu.Lock()
	r.seen[id] = time.Now().Add(-2 * fresh)
	r.mu.Unlock()
	if c := call(t, u, id, h); c != 0 {
		t.Fatal("来得久了应当恢复正常额度：", c)
	}
}

func TestUp(t *testing.T) { // 只回答在不在，不惊动电脑
	u := start(t, Default)
	h, id, err := enrol(t, u, "")
	if err != nil {
		t.Fatal(err)
	}
	ask := func(id string) string {
		r, err := http.Get(u + "/v1/up/" + id)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return strings.TrimSpace(string(b))
	}
	if a, b := ask(id), ask("nobody"); a != `{"up":true}` || b != `{"up":false}` {
		t.Fatal(a, b)
	}
	h.CloseNow()
	for range 100 {
		if ask(id) == `{"up":false}` {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("断开以后还说在线")
}
