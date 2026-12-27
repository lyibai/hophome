package link

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/lyibai/hophome/internal/e2e"
)

// wire 一段可以控制快慢、丢弃、改动的线路
type wire struct {
	mu    sync.Mutex
	to    func([]byte)
	delay time.Duration
	hook  func([]byte) [][]byte
	dead  bool
	ch    chan item
}

type item struct {
	at time.Time
	b  []byte
}

func (w *wire) Write(b []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.dead {
		return errors.New("断了")
	}
	out := [][]byte{b}
	if w.hook != nil {
		out = w.hook(b)
	}
	for _, x := range out {
		w.ch <- item{time.Now().Add(w.delay), bytes.Clone(x)}
	}
	return nil
}
func (w *wire) Close() { w.mu.Lock(); w.dead = true; w.mu.Unlock() }
func (w *wire) run() {
	for x := range w.ch {
		time.Sleep(time.Until(x.at))
		w.mu.Lock()
		f, d := w.to, w.dead
		w.mu.Unlock()
		if !d {
			f(x.b)
		}
	}
}

func newWire(d time.Duration) *wire { return &wire{delay: d, ch: make(chan item, 1<<16)} }

func pair(t *testing.T) (a, b *Session) {
	t.Helper()
	k, _ := e2e.NewKey()
	h, _ := e2e.NewKey()
	i, m, _ := e2e.Start(e2e.Connect, k, h.Public, nil, nil)
	q, err := e2e.Accept(h, m, nil)
	if err != nil {
		t.Fatal(err)
	}
	hc, r, _ := q.Reply(nil)
	c, _, err := i.Finish(r)
	if err != nil {
		t.Fatal(err)
	}
	a, b = New(t.Context(), c, true), New(t.Context(), hc, false)
	t.Cleanup(func() { a.Close(nil); b.Close(nil) })
	return
}

func connect(a, b *Session, id byte, kind string, d time.Duration) (ab, ba *wire, cut func()) {
	ab, ba = newWire(d), newWire(d)
	ab.to, ba.to = func([]byte) {}, func([]byte) {}
	rb, gb := b.Add(id, kind, ba)
	ab.mu.Lock()
	ab.to = rb
	ab.mu.Unlock()
	go ab.run()
	ra, ga := a.Add(id, kind, ab)
	ba.mu.Lock()
	ba.to = ra
	ba.mu.Unlock()
	go ba.run()
	return ab, ba, func() { ab.Close(); ba.Close(); ga(); gb() }
}

func message(n int) []byte {
	b := make([]byte, 4+rand.IntN(50000))
	binary.BigEndian.PutUint32(b, uint32(n))
	for i := 4; i < len(b); i++ {
		b[i] = byte(n + i)
	}
	return b
}

func expect(t *testing.T, s *Session, n int) {
	t.Helper()
	c, stop := context.WithTimeout(t.Context(), 15*time.Second)
	defer stop()
	for i := range n {
		b, err := s.Recv(c)
		if err != nil {
			t.Fatalf("第 %d 条：%v", i, err)
		}
		if int(binary.BigEndian.Uint32(b)) != i {
			t.Fatalf("顺序不对：等 %d，收到 %d", i, binary.BigEndian.Uint32(b))
		}
		for j := 4; j < len(b); j++ {
			if b[j] != byte(i+j) {
				t.Fatal("内容不对")
			}
		}
	}
}

func until(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(12 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatal("等不到：" + what)
}

func TestSwitchAndCut(t *testing.T) { // 发送途中换到更快的线路，再把它掐断，一条都不能丢、不能乱
	t.Parallel()
	a, b := pair(t)
	connect(a, b, 0, "relay", 40*time.Millisecond)
	const n = 400
	go func() {
		for i := range n {
			b.Send(message(i))
			time.Sleep(20 * time.Millisecond)
		}
	}()
	_, _, cut := connect(a, b, 1, "direct", 3*time.Millisecond)
	go func() {
		time.Sleep(5 * time.Second)
		if k, _ := b.Path(); k != "direct" {
			t.Errorf("没有换到更快的线路，还在 %s", k)
		}
		cut()
	}()
	expect(t, a, n)
	if k, _ := b.Path(); k != "relay" {
		t.Fatalf("直连断了应当回到中继，现在是 %q", k)
	}
	until(t, "确认收到后清掉缓存", func() bool { b.mu.Lock(); defer b.mu.Unlock(); return len(b.keep) == 0 && b.size == 0 })
}

func TestKeepFastRelay(t *testing.T) { // 直连更慢时不换
	t.Parallel()
	a, b := pair(t)
	connect(a, b, 0, "relay", 2*time.Millisecond)
	connect(a, b, 1, "direct", 120*time.Millisecond)
	time.Sleep(5 * time.Second)
	if k, _ := a.Path(); k != "relay" {
		t.Fatalf("换到了更慢的 %s", k)
	}
}

func TestReplayAndDrop(t *testing.T) { // 每一帧都放两遍，还丢掉一部分：不重复、不缺
	t.Parallel()
	a, b := pair(t)
	ab, _, _ := connect(a, b, 0, "relay", time.Millisecond)
	n, seen := 0, [][]byte{}
	ab.mu.Lock()
	ab.hook = func(f []byte) [][]byte {
		n++
		if f[0] == e2e.Data && n%7 == 0 && n < 100 {
			return nil
		}
		seen = append(seen, bytes.Clone(f))
		return [][]byte{f, f, seen[len(seen)/2]}
	}
	ab.mu.Unlock()
	for i := range 60 {
		a.Send(message(i))
	}
	expect(t, b, 60)
	c, stop := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer stop()
	if _, err := b.Recv(c); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("重放的内容被当成新的收下了")
	}
}

func TestTamperCloses(t *testing.T) {
	t.Parallel()
	a, b := pair(t)
	ab, _, _ := connect(a, b, 0, "relay", 0)
	until(t, "连通", func() bool { _, r := a.Path(); return r > 0 })
	ab.mu.Lock()
	ab.hook = func(f []byte) [][]byte { f = bytes.Clone(f); f[len(f)/2] ^= 1; return [][]byte{f} }
	ab.mu.Unlock()
	a.Send([]byte("hi"))
	select {
	case <-b.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("内容被改动，会话却没有断开")
	}
	if !errors.Is(b.Err(), e2e.ErrAuth) {
		t.Fatal(b.Err())
	}
}

func TestAllPathsLost(t *testing.T) {
	t.Parallel()
	a, b := pair(t)
	_, _, cut := connect(a, b, 0, "relay", 0)
	until(t, "连通", func() bool { _, r := a.Path(); return r > 0 })
	cut()
	for _, s := range []*Session{a, b} {
		select {
		case <-s.Done():
		case <-time.After(time.Second):
			t.Fatal("线路都断了，会话还在")
		}
	}
	if a.Send([]byte("x")) == nil {
		t.Fatal("断开后还能发")
	}
}

func TestReplayWindow(t *testing.T) {
	var r replay
	for _, x := range []struct {
		n  uint64
		ok bool
	}{{0, true}, {0, false}, {5, true}, {3, true}, {3, false}, {5, false}, {3000, true}, {5, false}, {2999, true}, {2999, false}, {900, false}, {1 << 30, true}, {1<<30 - 1, true}, {3000, false}} {
		if r.fresh(x.n) != x.ok {
			t.Fatalf("%d 应为 %v", x.n, x.ok)
		}
	}
}

func TestTamperDropsOnlyThatPath(t *testing.T) { // 一台中继动手脚，不能连累别的线路
	t.Parallel()
	a, b := pair(t)
	ab, _, _ := connect(a, b, 0, "relay", 0)
	connect(a, b, 1, "relay", 20*time.Millisecond)
	until(t, "连通", func() bool { _, r := a.Path(); return r > 0 })
	time.Sleep(300 * time.Millisecond)
	ab.mu.Lock()
	ab.hook = func(f []byte) [][]byte { f = bytes.Clone(f); f[len(f)/2] ^= 1; return [][]byte{f, f} }
	ab.mu.Unlock()
	for _, m := range []string{"一", "二"} {
		a.Send([]byte(m))
		c, stop := context.WithTimeout(t.Context(), 10*time.Second)
		if g, err := b.Recv(c); err != nil || string(g) != m {
			t.Fatalf("%q %v", g, err)
		}
		stop()
	}
}
