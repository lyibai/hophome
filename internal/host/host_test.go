package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/lyibai/hophome/internal/desk"
	"github.com/lyibai/hophome/internal/e2e"
	"github.com/lyibai/hophome/internal/link"
	"github.com/lyibai/hophome/internal/relay"
)

// tap 记下经过中继的每一个字节，相当于在中继上抓包
type tap struct {
	net.Listener
	mu  sync.Mutex
	buf bytes.Buffer
}
type tapConn struct {
	net.Conn
	t *tap
}

func (t *tap) Accept() (net.Conn, error) { c, err := t.Listener.Accept(); return tapConn{c, t}, err }
func (c tapConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.t.mu.Lock()
	c.t.buf.Write(b[:n])
	c.t.mu.Unlock()
	return n, err
}
func (c tapConn) Write(b []byte) (int, error) {
	c.t.mu.Lock()
	c.t.buf.Write(b)
	c.t.mu.Unlock()
	return c.Conn.Write(b)
}

func startRelay(t *testing.T) (string, *tap) {
	t.Helper()
	s := httptest.NewUnstartedServer(relay.New(relay.Default).Handler())
	p := &tap{Listener: s.Listener}
	s.Listener = p
	s.Start()
	t.Cleanup(s.Close)
	return s.URL, p
}

// startHost 桌面换成回声：收到什么发回什么，前面加上权限
func startHost(t *testing.T, url string) (*Store, *Config) {
	t.Helper()
	st := &Store{Dir: t.TempDir()}
	if _, err := st.Init("家里的电脑"); err != nil {
		t.Fatal(err)
	}
	st.Edit(func(c *Config) error { c.Relays, c.Page = []string{url}, url; return nil })
	c, err := st.NewInvite(false, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	h := New(st)
	h.Notify = func(string, string, bool) {}
	h.Desktop = func(ctx context.Context, c desk.Conn, o desk.Opts) {
		for {
			b, err := c.Recv(ctx)
			if err != nil {
				return
			}
			p := "操作:"
			if o.ViewOnly {
				p = "只看:"
			}
			c.Send(append([]byte(p), b...))
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.Run(ctx); close(done) }()
	t.Cleanup(func() {
		stop()
		<-done
		for range 200 { // 会话收尾时还会写连接记录
			h.mu.Lock()
			n := len(h.live)
			h.mu.Unlock()
			if n == 0 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(50 * time.Millisecond)
	})
	for range 200 {
		ws, err := Dial(t.Context(), url, "/v1/to/"+c.Mailbox())
		if err != nil {
			t.Fatal(err)
		}
		rc, done := context.WithTimeout(t.Context(), 100*time.Millisecond)
		_, _, err = ws.Read(rc)
		done()
		ws.CloseNow()
		if websocket.CloseStatus(err) != 4404 {
			return st, c
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("没有挂上号")
	return nil, nil
}

type viewer struct {
	*link.Session
	sig chan map[string]any
}

func (v *viewer) wait(t *testing.T, typ string) map[string]any {
	t.Helper()
	for {
		select {
		case m := <-v.sig:
			if m["t"] == typ {
				return m
			}
		case <-v.Done():
			t.Fatalf("等 %s 时断开：%v", typ, v.Err())
		case <-time.After(8 * time.Second):
			t.Fatalf("等不到 %s", typ)
		}
	}
}

func (v *viewer) echo(t *testing.T, s, want string) {
	t.Helper()
	c, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	v.Send([]byte(s))
	if b, err := v.Recv(c); err != nil || string(b) != want {
		t.Fatalf("收到 %q，%v", b, err)
	}
}

func dial(t *testing.T, url string, c *Config, mode byte, me e2e.Key, hostKey, psk []byte) (*viewer, error) {
	t.Helper()
	ws, err := Dial(t.Context(), url, "/v1/to/"+c.Mailbox())
	if err != nil {
		return nil, err
	}
	i, m, err := e2e.Start(mode, me, hostKey, psk, []byte(`{"name":"我的手机"}`))
	if err != nil {
		t.Fatal(err)
	}
	ws.Write(t.Context(), websocket.MessageBinary, m)
	rc, done := context.WithTimeout(t.Context(), 5*time.Second)
	defer done()
	_, b, err := ws.Read(rc)
	if err != nil {
		return nil, err
	}
	cr, _, err := i.Finish(b)
	if err != nil {
		return nil, err
	}
	v := &viewer{link.New(t.Context(), cr, true), make(chan map[string]any, 32)}
	v.Listen(func(b json.RawMessage) { var m map[string]any; json.Unmarshal(b, &m); v.sig <- m })
	recv, gone := v.Add(0, "relay", link.WS(t.Context(), ws))
	go link.Pump(t.Context(), ws, recv, gone)
	t.Cleanup(func() { v.Close(nil) })
	return v, nil
}

func paired(t *testing.T, url string, c *Config) (e2e.Key, *viewer) {
	t.Helper()
	me, _ := e2e.NewKey()
	v, err := dial(t, url, c, e2e.Pair, me, c.Key().Public, c.Invite.Secret)
	if err != nil {
		t.Fatal(err)
	}
	v.wait(t, "ready")
	return me, v
}

func TestPairConnectAndRelaySeesNothing(t *testing.T) {
	t.Parallel()
	url, tapped := startRelay(t)
	st, c := startHost(t, url)
	me, v := paired(t, url, c)
	v.Signal(signal{T: "desktop"})
	v.echo(t, "机密内容", "操作:机密内容")
	v.Close(nil)

	if _, err := dial(t, url, c, e2e.Pair, me, c.Key().Public, c.Invite.Secret); err == nil {
		t.Fatal("配对口令用了第二次")
	}
	v, err := dial(t, url, c, e2e.Connect, me, c.Key().Public, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := v.wait(t, "ready"); r["name"] != "家里的电脑" {
		t.Fatal(r)
	}
	v.Signal(signal{T: "desktop"})
	v.echo(t, "机密内容", "操作:机密内容")

	n, _ := st.Load()
	tapped.mu.Lock()
	b := bytes.Clone(tapped.buf.Bytes())
	tapped.mu.Unlock()
	b = unmask(t, b)
	if len(b) < 500 {
		t.Fatal("没有抓到内容")
	}
	for what, x := range map[string][]byte{"内容": []byte("机密内容"), "手机名": []byte("我的手机"), "电脑名": []byte("家里的电脑"), "信令": []byte("ready"), "手机公钥": me.Public, "电脑公钥": n.Key().Public, "口令": c.Invite.Secret} {
		if bytes.Contains(b, x) {
			t.Errorf("在中继上能看到%s", what)
		}
	}
	if len(st.Records()) != 4 {
		t.Errorf("连接记录应有 4 条：%v", st.Records())
	}
}

// unmask 浏览器方向的 WebSocket 帧带掩码，先还原再找。每个位置都试着当成帧头解一遍，解出来的都附在后面
func unmask(t *testing.T, b []byte) []byte {
	out := bytes.Clone(b)
	for i := 0; i+14 < len(b); i++ {
		if b[i] != 0x82 && b[i] != 0x81 || b[i+1]&0x80 == 0 {
			continue
		}
		n, h := int(b[i+1]&0x7f), i+2
		if n == 126 {
			n, h = int(b[h])<<8|int(b[h+1]), h+2
		} else if n == 127 {
			continue
		}
		k := b[h : h+4]
		for j := 0; j < n && h+4+j < len(b); j++ {
			out = append(out, b[h+4+j]^k[j%4])
		}
	}
	if !bytes.Contains(out, []byte{e2e.Hello, e2e.Connect}) {
		t.Fatal("抓包没有还原出握手，检查就不算数")
	}
	return out
}

func TestRejects(t *testing.T) {
	t.Parallel()
	url, _ := startRelay(t)
	st, c := startHost(t, url)
	stranger, _ := e2e.NewKey()
	if _, err := dial(t, url, c, e2e.Connect, stranger, c.Key().Public, nil); err == nil {
		t.Fatal("没配对过的设备连上了")
	}
	if _, err := dial(t, url, c, e2e.Pair, stranger, c.Key().Public, make([]byte, 32)); err == nil {
		t.Fatal("口令不对也配对了")
	}
	other, _ := e2e.NewKey()
	if _, err := dial(t, url, c, e2e.Pair, stranger, other.Public, c.Invite.Secret); err == nil {
		t.Fatal("对方不是二维码里那台电脑，却连上了")
	}
	st.Edit(func(c *Config) error { c.Invite.Until = time.Now().Add(-time.Second); return nil })
	if _, err := dial(t, url, c, e2e.Pair, stranger, c.Key().Public, c.Invite.Secret); err == nil {
		t.Fatal("过期的二维码还能用")
	}
	if n, _ := st.Load(); len(n.Devices) != 0 {
		t.Fatal("被拒绝的设备留在了名单里")
	}
}

func TestReplayedHello(t *testing.T) { // 中继把录下来的握手再放一遍
	t.Parallel()
	url, _ := startRelay(t)
	st, c := startHost(t, url)
	me, v := paired(t, url, c)
	v.Close(nil)
	_, m, _ := e2e.Start(e2e.Connect, me, c.Key().Public, nil, []byte(`{}`))
	n := len(st.Records())
	for range 2 {
		ws, err := Dial(t.Context(), url, "/v1/to/"+c.Mailbox())
		if err != nil {
			t.Fatal(err)
		}
		defer ws.CloseNow()
		ws.Write(t.Context(), websocket.MessageBinary, m)
		rc, done := context.WithTimeout(t.Context(), 3*time.Second)
		if _, _, err := ws.Read(rc); err != nil { // 会有回复，但没有私钥就解不开
			t.Fatal(err)
		}
		done()
		ws.Write(t.Context(), websocket.MessageBinary, append([]byte{e2e.Data, 0, 0, 0, 0, 0, 0, 0, 0}, make([]byte, 40)...))
		rc, done = context.WithTimeout(t.Context(), 3*time.Second)
		if _, _, err := ws.Read(rc); err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("伪造的内容没有让会话断开")
		}
		done()
	}
	if len(st.Records()) != n {
		t.Fatal("重放的握手启动了会话")
	}
}

func TestPermissions(t *testing.T) {
	t.Parallel()
	url, _ := startRelay(t)
	st, c := startHost(t, url)
	me, v := paired(t, url, c)
	gone := func(what string) {
		t.Helper()
		select {
		case <-v.Done():
		case <-time.After(5 * time.Second):
			t.Fatal(what + "后连接还在")
		}
	}
	st.Edit(func(c *Config) error { c.Devices[0].ViewOnly = true; return nil })
	gone("改成只能看")
	v, err := dial(t, url, c, e2e.Connect, me, c.Key().Public, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v.wait(t, "ready")["view"] != true {
		t.Fatal("没有告诉对方只能看")
	}
	v.Signal(signal{T: "desktop"})
	v.echo(t, "x", "只看:x")
	n, _ := st.Load()
	if err := st.Remove(n.Devices[0].ID()); err != nil {
		t.Fatal(err)
	}
	gone("移除")
	if _, err := dial(t, url, c, e2e.Connect, me, c.Key().Public, nil); err == nil {
		t.Fatal("移除的设备又连上了")
	}
}

func TestDirectAndOwnRelay(t *testing.T) { // 直连，再经自己的另一台电脑，两台电脑之间没有配对过
	t.Parallel()
	url, _ := startRelay(t)
	_, c1 := startHost(t, url)
	_, c2 := startHost(t, url)
	_, v := paired(t, url, c1)
	_, via := paired(t, url, c2)
	v.Signal(signal{T: "desktop"})
	add := func(id byte, kind string) (string, func(string) error) {
		o, fin, err := (&link.Net{}).Offer(t.Context(), nil, func(p link.Pipe, pump func(func([]byte), func())) { pump(v.Add(id, kind, p)) })
		if err != nil {
			t.Fatal(err)
		}
		return o, fin
	}
	has := func(kind string) {
		t.Helper()
		for range 700 {
			if k, r := v.Path(); k == kind && r > 0 {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		k, r := v.Path()
		t.Fatalf("没有换到 %s，还在 %s（%v）", kind, k, r)
	}
	o, fin := add(1, "own")
	via.Signal(signal{T: "bridge", ID: 1, SDP: o})
	b := via.wait(t, "bridge")
	v.Signal(signal{T: "offer", ID: 1, Kind: "own", SDP: b["offer"].(string)})
	if err := fin(b["answer"].(string)); err != nil {
		t.Fatal(err)
	}
	via.Signal(signal{T: "bridge2", ID: 1, SDP: v.wait(t, "answer")["sdp"].(string)})
	has("own")
	v.echo(t, "经自己的电脑", "操作:经自己的电脑")
	via.Close(nil) // 那台电脑断开，要自动回到中继
	has("relay")
	v.echo(t, "回到中继", "操作:回到中继")

	o, fin = add(2, "direct")
	v.Signal(signal{T: "offer", ID: 2, Kind: "direct", SDP: o})
	if err := fin(v.wait(t, "answer")["sdp"].(string)); err != nil {
		t.Fatal(err)
	}
	has("direct")
	v.echo(t, "直连", "操作:直连")
}

func TestPlainHTTPRefused(t *testing.T) {
	if _, err := Dial(t.Context(), "http://relay.example", "/v1/host"); err == nil {
		t.Fatal("不加密的中继地址应当拒绝")
	}
}

func TestStatusHasNoDevices(t *testing.T) {
	url, _ := startRelay(t)
	_, c := startHost(t, url)
	r, err := http.Get(url + "/v1/status")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	if !bytes.Contains(b, []byte(`"hosts":1`)) || bytes.Contains(b, []byte(c.Mailbox())) {
		t.Fatalf("%s", b)
	}
}
