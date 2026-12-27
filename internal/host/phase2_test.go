package host

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/lyibai/hophome/internal/desk"
	"github.com/lyibai/hophome/internal/e2e"
	"github.com/lyibai/hophome/internal/link"
	"github.com/lyibai/hophome/internal/relay"
	"github.com/lyibai/hophome/internal/roster"
	"github.com/lyibai/hophome/internal/wire"
)

func connect(t *testing.T, url string, c *Config, me e2e.Key) *viewer {
	t.Helper()
	v, err := dial(t, url, c, e2e.Connect, me, c.Key().Public, nil)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func (v *viewer) json(m any) {
	b, _ := json.Marshal(m)
	v.Send(append([]byte{wire.JSON}, b...))
}

// next 等到一条 JSON，途中的数据帧交给 f
func (v *viewer) next(t *testing.T, typ string, f func([]byte)) map[string]any {
	t.Helper()
	c, stop := context.WithTimeout(t.Context(), 8*time.Second)
	defer stop()
	for {
		b, err := v.Recv(c)
		if err != nil {
			t.Fatalf("等不到 %s：%v", typ, err)
		}
		if b[0] != wire.JSON {
			if f != nil {
				f(b)
			}
			continue
		}
		var m map[string]any
		json.Unmarshal(b[1:], &m)
		if m["t"] == typ {
			return m
		}
		if m["t"] == "fail" {
			t.Fatalf("等 %s 时失败：%v", typ, m["m"])
		}
	}
}

func TestSecondRelay(t *testing.T) { // 从另一台中继再接一条线路，关掉第一台也不断
	t.Parallel()
	s1 := httptest.NewServer(relay.New(relay.Default).Handler())
	defer s1.Close()
	url2, _ := startRelay(t)
	st, c := startHost(t, s1.URL)
	st.Edit(func(c *Config) error { c.Relays = append(c.Relays, url2); return nil })
	_, v := paired(t, s1.URL, c)
	v.Signal(signal{T: "desktop"})
	v.echo(t, "a", "操作:a")
	key := make([]byte, 32)
	rand.Read(key)
	v.Signal(signal{T: "join", ID: 9, Ticket: key})
	v.wait(t, "join")
	var ws *websocket.Conn
	for i := 0; ; i++ { // 电脑过几秒才会去第二台中继挂号
		ws, _ = Dial(t.Context(), url2, "/v1/to/"+c.Mailbox())
		rc, done := context.WithTimeout(t.Context(), 200*time.Millisecond)
		_, _, err := ws.Read(rc)
		done()
		if websocket.CloseStatus(err) != 4404 {
			break
		}
		if i > 60 {
			t.Fatal("没有在第二台中继挂号")
		}
		time.Sleep(100 * time.Millisecond)
	}
	ws, _ = Dial(t.Context(), url2, "/v1/to/"+c.Mailbox())
	ws.Write(t.Context(), websocket.MessageBinary, append([]byte{joinMore}, key...))
	recv, gone := v.Add(9, "relay", link.WS(t.Context(), ws))
	go link.Pump(t.Context(), ws, recv, gone)
	v.echo(t, "b", "操作:b")
	time.Sleep(300 * time.Millisecond)
	s1.CloseClientConnections()
	v.echo(t, "c", "操作:c")

	ws2, _ := Dial(t.Context(), url2, "/v1/to/"+c.Mailbox()) // 同一张票再用一次
	defer ws2.CloseNow()
	ws2.Write(t.Context(), websocket.MessageBinary, append([]byte{joinMore}, key...))
	rc, done := context.WithTimeout(t.Context(), 3*time.Second)
	defer done()
	if _, _, err := ws2.Read(rc); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("票用了第二次：", err)
	}
}

func TestLostDevice(t *testing.T) { // 新设备会提醒，丢了的设备能用另一台移除
	t.Parallel()
	url, _ := startRelay(t)
	st, c := startHost(t, url)
	phone, v := paired(t, url, c)
	c, _ = st.NewInvite(false, time.Minute)
	laptop, w := paired(t, url, c)
	if n := v.wait(t, "news")["new"].([]any); len(n) != 1 {
		t.Fatal("正连着的设备没有收到新设备提醒")
	}
	c, _ = st.NewInvite(true, time.Minute)
	guest, g := paired(t, url, c)
	g.Signal(signal{T: "devices"})
	g.Signal(signal{T: "remove", Device: Device{Key: phone.Public}.ID()})
	w.Close(nil)
	w = connect(t, url, c, laptop)
	r := w.wait(t, "ready")
	if n := r["new"].([]any); len(n) != 1 || n[0].(map[string]any)["id"] != (Device{Key: guest.Public}).ID() {
		t.Fatal("再次连入时应当提醒之后新配对的那一台：", n)
	}
	w.Signal(signal{T: "devices"})
	if l := w.wait(t, "devices")["list"].([]any); len(l) != 3 {
		t.Fatal("只能看的设备不该能移除别人：", l)
	}
	w.Signal(signal{T: "remove", Device: Device{Key: phone.Public}.ID()})
	if l := w.wait(t, "devices")["list"].([]any); len(l) != 2 {
		t.Fatal(l)
	}
	select {
	case <-v.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("移除后那台设备还连着")
	}
	if _, err := dial(t, url, c, e2e.Connect, phone, c.Key().Public, nil); err == nil {
		t.Fatal("移除后又连上了")
	}
}

func TestFiles(t *testing.T) {
	t.Parallel()
	url, _ := startRelay(t)
	st, c := startHost(t, url)
	me, v := paired(t, url, c)
	v.Signal(signal{T: "files"})
	dir := t.TempDir()
	data := make([]byte, 3<<20+123)
	rand.Read(data)
	chunk := func(id uint32, off int, b []byte) {
		m := append([]byte{wire.File}, make([]byte, 12)...)
		binary.BigEndian.PutUint32(m[1:], id)
		binary.BigEndian.PutUint64(m[5:], uint64(off))
		v.Send(append(m, b...))
	}
	up := func(id uint32, name string, over bool) {
		v.json(map[string]any{"t": "put", "id": id, "path": filepath.Join(dir, name), "size": len(data), "over": over})
	}
	up(1, "图 片.bin", false)
	v.next(t, "go", nil)
	for o := 0; o < len(data); o += 200_000 {
		chunk(1, o, data[o:min(len(data), o+200_000)])
	}
	v.next(t, "done", nil)
	if b, _ := os.ReadFile(filepath.Join(dir, "图 片.bin")); !bytes.Equal(b, data) {
		t.Fatal("上传后内容不一样")
	}
	up(2, "图 片.bin", false)
	if m := v.next2(t); m["t"] != "fail" {
		t.Fatal("没有同意就覆盖了同名文件：", m)
	}
	up(3, "半个.bin", false) // 传到一半取消，不能留下残缺的文件
	v.next(t, "go", nil)
	chunk(3, 0, data[:1000])
	v.json(map[string]any{"t": "stop", "id": 3})
	v.json(map[string]any{"t": "list", "id": 4, "path": dir})
	if l := v.next(t, "list", nil)["items"].([]any); len(l) != 1 {
		t.Fatal(l)
	}
	if es, _ := os.ReadDir(dir); len(es) != 1 {
		t.Fatal("留下了没传完的文件")
	}
	v.json(map[string]any{"t": "get", "id": 5, "path": filepath.Join(dir, "图 片.bin")})
	got := []byte{}
	v.next(t, "done", func(b []byte) {
		if int(binary.BigEndian.Uint64(b[5:])) != len(got) {
			t.Error("顺序不对")
		}
		got = append(got, b[13:]...)
	})
	if !bytes.Equal(got, data) {
		t.Fatal("下载后内容不一样")
	}
	v.json(map[string]any{"t": "rm", "id": 6, "path": dir})
	if m := v.next2(t); m["t"] != "fail" {
		t.Fatal("把有东西的文件夹删了")
	}
	v.json(map[string]any{"t": "list", "id": 7, "path": "相对路径"})
	if m := v.next2(t); m["t"] != "fail" {
		t.Fatal(m)
	}

	st.Edit(func(c *Config) error { c.Devices[0].NoFiles, c.Devices[0].NoShell = true, true; return nil })
	<-v.Done()
	for _, what := range []string{"files", "shell"} {
		v = connect(t, url, c, me)
		if v.wait(t, "ready")[what] != false {
			t.Fatal("没有告诉对方不能用")
		}
		v.Signal(signal{T: what})
		select {
		case <-v.Done():
		case <-time.After(5 * time.Second):
			t.Fatalf("关掉以后还能用 %s", what)
		}
	}
}

func (v *viewer) next2(t *testing.T) (m map[string]any) {
	t.Helper()
	c, stop := context.WithTimeout(t.Context(), 8*time.Second)
	defer stop()
	b, err := v.Recv(c)
	if err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(b[1:], &m)
	return
}

func TestShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	t.Parallel()
	url, _ := startRelay(t)
	_, c := startHost(t, url)
	_, v := paired(t, url, c)
	v.Signal(signal{T: "shell"})
	v.json(map[string]any{"t": "resize", "cols": 91, "rows": 33})
	v.Send(append([]byte{wire.Term}, "stty size; echo $((40+2)); exit\n"...))
	out := ""
	v.next(t, "exit", func(b []byte) { out += string(b[1:]) })
	if !strings.Contains(out, "33 91") || !strings.Contains(out, "42") {
		t.Fatalf("%q", out)
	}
}

func TestTemporaryHelp(t *testing.T) { // 临时协助：要当面同意，不会被记住
	t.Parallel()
	url, _ := startRelay(t)
	st := &Store{Dir: t.TempDir()}
	st.Init("朋友的电脑")
	st.Edit(func(c *Config) error { c.Relays = []string{url}; return nil })
	h := New(st)
	h.Notify = func(string, string, bool) {}
	h.Desktop = func(ctx context.Context, c desk.Conn, _ desk.Opts) { c.Send([]byte("看到了")); <-ctx.Done() }
	yes := false
	h.Ask = func(n string) bool { return yes && n == "我的手机" }
	go h.Run(t.Context())
	me, _ := e2e.NewKey()
	for _, ok := range []bool{false, true} {
		yes = ok
		c, _ := st.NewInvite(false, time.Minute)
		var v *viewer
		var err error
		for range 100 {
			if v, err = dial(t, url, c, e2e.Pair, me, c.Key().Public, c.Invite.Secret); err == nil || websocket.CloseStatus(err) != 4404 {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			select {
			case <-v.Done():
			case <-time.After(3 * time.Second):
				t.Fatal("没同意也连上了")
			}
			continue
		}
		if r := v.wait(t, "ready"); r["files"] != false || r["shell"] != false || r["bridge"] != false {
			t.Fatal("临时协助只能操作桌面：", r)
		}
		v.Signal(signal{T: "desktop"})
		cx, stop := context.WithTimeout(t.Context(), 3*time.Second)
		if b, err := v.Recv(cx); err != nil || string(b) != "看到了" {
			t.Fatal(string(b), err)
		}
		stop()
		if n, _ := st.Load(); len(n.Devices) != 0 {
			t.Fatal("协助结束后还记着对方")
		}
		if _, err := dial(t, url, c, e2e.Connect, me, c.Key().Public, nil); err == nil {
			t.Fatal("临时协助之后又自己连了进来")
		}
	}
}

func TestRelaysFromList(t *testing.T) { // 不指定中继，从签名的名单里挑，操作端按规则能找到
	t.Parallel()
	var es []roster.Entry
	for _, o := range []string{"a", "b", "c", "d", "e"} {
		u, _ := startRelay(t)
		es = append(es, roster.Entry{URL: u, Owner: o})
	}
	es = append(es, roster.Entry{URL: "http://127.0.0.1:1", Owner: "坏的"})
	pub, k, _ := ed25519.GenerateKey(nil)
	b, err := roster.Sign(k, roster.List{Name: "测试", At: time.Now(), Until: time.Now().Add(time.Hour), Relays: es})
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(b) }))
	defer web.Close()
	st := &Store{Dir: t.TempDir()}
	st.Init("pc")
	st.Edit(func(c *Config) error {
		c.Lists, c.Page = []roster.Source{{Name: "测试", URLs: []string{web.URL}, Key: pub}}, "https://page.example"
		return nil
	})
	h := New(st)
	go h.Run(t.Context())
	c, _ := st.NewInvite(false, time.Minute)
	me, _ := e2e.NewKey()
	for _, e := range roster.ByRule(c.Mailbox(), es, 2) {
		if e.Owner == "坏的" {
			continue
		}
		var v *viewer
		for range 200 {
			if v, err = dial(t, e.URL, c, e2e.Pair, me, c.Key().Public, c.Invite.Secret); err == nil || websocket.CloseStatus(err) != 4404 {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err != nil {
			t.Fatal("按规则算出的中继上找不到这台电脑：", err)
		}
		r := v.wait(t, "ready")
		if n := len(r["relays"].([]any)); n < 2 || n > 4 {
			t.Fatal("应当同时挂 2 到 4 台：", r["relays"])
		}
		c, _ = st.NewInvite(false, time.Minute)
	}
}

func TestInviteByDevice(t *testing.T) { // 已配对的设备请另一台进来：权限不能比它多，它被移除时邀请作废
	t.Parallel()
	url, _ := startRelay(t)
	st, c := startHost(t, url)
	phone, v := paired(t, url, c)
	id := Device{Key: phone.Public}.ID()
	st.Edit(func(c *Config) error { c.Find(phone.Public).NoShell = true; return nil })
	<-v.Done()
	v = connect(t, url, c, phone)
	v.wait(t, "ready")
	ask := func() *Config {
		t.Helper()
		v.Signal(signal{T: "invite"})
		if v.wait(t, "invite")["link"] == "" {
			t.Fatal("没有给链接")
		}
		c, err := st.Load()
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	tablet, w := paired(t, url, ask())
	w.Close(nil)
	if c, _ = st.Load(); !c.Find(tablet.Public).NoShell || c.Find(tablet.Public).ViewOnly {
		t.Fatal("新设备的权限应当和发邀请的一样")
	}
	n := ask()
	if err := st.Remove(id); err != nil {
		t.Fatal(err)
	}
	k, _ := e2e.NewKey()
	if _, err := dial(t, url, n, e2e.Pair, k, n.Key().Public, n.Invite.Secret); err == nil {
		t.Fatal("发邀请的设备已被移除，邀请还能用")
	}
	c, _ = st.NewInvite(true, time.Minute)
	_, g := paired(t, url, c)
	g.Signal(signal{T: "invite"})
	g.Signal(signal{T: "devices"})
	time.Sleep(300 * time.Millisecond)
	if c, _ = st.Load(); c.Invite != nil {
		t.Fatal("只能看的设备不该能请别人进来")
	}
}

func TestLockOnLeave(t *testing.T) { // 自己断开马上锁；掉线等一等，又连上就不锁；没要求就不锁
	t.Parallel()
	url, _ := startRelay(t)
	st := &Store{Dir: t.TempDir()}
	st.Init("办公室")
	st.Edit(func(c *Config) error { c.Relays = []string{url}; return nil })
	c, _ := st.NewInvite(false, time.Minute)
	locked := make(chan bool, 9)
	h := New(st)
	h.Notify = func(string, string, bool) {}
	h.Desktop = func(ctx context.Context, c desk.Conn, _ desk.Opts) { c.Send([]byte("好")); c.Recv(ctx) }
	h.CanLock, h.Lock, h.grace = func() bool { return true }, func() error { locked <- true; return nil }, 700*time.Millisecond
	go h.Run(t.Context())
	time.Sleep(300 * time.Millisecond)
	me, v := paired(t, url, c)
	v.Close(nil)
	open := func(on bool) *viewer {
		v := connect(t, url, c, me)
		if v.wait(t, "ready")["lock"] != true {
			t.Fatal("没有说能锁屏")
		}
		v.Signal(signal{T: "lock", On: on})
		v.Signal(signal{T: "desktop"})
		if _, err := v.Recv(t.Context()); err != nil {
			t.Fatal(err)
		}
		return v
	}
	is := func(want bool, d time.Duration, why string) {
		t.Helper()
		select {
		case <-locked:
			if !want {
				t.Fatal("不该锁：" + why)
			}
		case <-time.After(d):
			if want {
				t.Fatal("没有锁：" + why)
			}
		}
	}
	v = open(false)
	v.Signal(signal{T: "bye"})
	time.Sleep(100 * time.Millisecond)
	v.Close(nil)
	is(false, time.Second, "没有要求")
	v = open(true)
	v.Close(nil)
	v = open(true)
	is(false, 1500*time.Millisecond, "掉线后又连上了")
	v.Signal(signal{T: "bye"})
	time.Sleep(100 * time.Millisecond)
	v.Close(nil)
	is(true, 600*time.Millisecond, "自己断开")
	v = open(true)
	v.Close(nil)
	is(true, 5*time.Second, "掉线")
}

func TestRecordsAndRename(t *testing.T) {
	t.Parallel()
	url, _ := startRelay(t)
	st, c := startHost(t, url)
	me, v := paired(t, url, c)
	n, _ := st.Load()
	v.Signal(signal{T: "rename", Device: n.Devices[0].ID(), Name: " 旧手机\n "})
	if l := v.wait(t, "devices")["list"].([]any); l[0].(map[string]any)["name"] != "旧手机" {
		t.Fatal(l)
	}
	v.Close(nil)
	v = connect(t, url, c, me)
	v.wait(t, "ready")
	v.Signal(signal{T: "log"})
	if l := v.wait(t, "log")["list"].([]any); len(l) == 0 || l[0].(map[string]any)["what"] != "配对" {
		t.Fatal(l)
	}
	if n, _ = st.Load(); n.Devices[0].Name != "旧手机" {
		t.Fatal("连上以后名字又变回去了：" + n.Devices[0].Name)
	}
}
