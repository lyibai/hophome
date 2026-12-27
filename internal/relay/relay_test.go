package relay

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/stun/v4"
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
	if _, err := read(t, dial(t, u, "/v1/join/"+m["c"])); websocket.CloseStatus(err) != 4404 {
		t.Fatal("同一张票用了两次：", err)
	}
	a.Write(t.Context(), websocket.MessageBinary, []byte("x"))
	if _, x, err := b.Read(t.Context()); err != nil || string(x) != "x" {
		t.Fatal(string(x), err)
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
