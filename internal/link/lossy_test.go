package link

import (
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"
)

// farConn 一头的 UDP 口：发出去的包晚到 delay，按 rate（字节/秒）排队，排满 queue 就丢，另外随机丢 loss
type farConn struct {
	*net.UDPConn
	delay, queue time.Duration
	rate, loss   float64
	mu           sync.Mutex
	free         time.Time
	q            chan late
}

type late struct {
	at time.Time
	b  []byte
	to net.Addr
}

func far(t *testing.T, delay, queue time.Duration, rate, loss float64) *farConn {
	u, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	u.SetReadBuffer(4 << 20)
	f := &farConn{UDPConn: u, delay: delay, queue: queue, rate: rate, loss: loss, q: make(chan late, 1<<16)}
	go func() {
		for p := range f.q {
			time.Sleep(time.Until(p.at))
			u.WriteTo(p.b, p.to)
		}
	}()
	t.Cleanup(func() { u.Close() })
	return f
}

func (f *farConn) WriteTo(b []byte, to net.Addr) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	if f.free.Before(now) {
		f.free = now
	}
	if f.free.Sub(now) > f.queue || rand.Float64() < f.loss {
		return len(b), nil
	}
	f.free = f.free.Add(time.Duration(float64(len(b)) / f.rate * 1e9))
	select {
	case f.q <- late{f.free.Add(f.delay), append([]byte(nil), b...), to}:
	default:
	}
	return len(b), nil
}
func (f *farConn) WriteToUDPAddrPort(b []byte, to netip.AddrPort) (int, error) {
	return f.WriteTo(b, net.UDPAddrFromAddrPort(to))
}

func farNet(f *farConn) *Net {
	return &Net{set: func(e *webrtc.SettingEngine) {
		e.SetICEUDPMux(ice.NewUDPMuxDefault(ice.UDPMuxParams{UDPConn: f}))
		e.SetIncludeLoopbackCandidate(true)
	}}
}

// farPair 隔着慢网络的一对直连数据通道
func farPair(t *testing.T, delay, queue time.Duration, rate, loss float64) (a, b *dcPipe) {
	t.Helper()
	na, nb := farNet(far(t, delay, queue, rate, loss)), farNet(far(t, delay, queue, rate, loss))
	ca, cb := make(chan *dcPipe, 1), make(chan *dcPipe, 1)
	o, fin, err := na.offer(t.Context(), nil, func(p *dcPipe) { ca <- p })
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := nb.answer(t.Context(), o, nil, func(p *dcPipe) { cb <- p })
	if err != nil {
		t.Fatal(err)
	}
	if err := fin(s); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case a = <-ca:
		case b = <-cb:
		case <-time.After(20 * time.Second):
			t.Fatal("没有连上")
		}
	}
	t.Cleanup(func() { a.Close(); b.Close() })
	return
}

// farCases 用来比较的几种线路
var farCases = []struct {
	name       string
	rtt        time.Duration
	mbps, loss float64
}{
	{"近，不丢包", 20 * time.Millisecond, 50, 0}, {"跨国，不丢包", 200 * time.Millisecond, 20, 0},
	{"跨国，丢 0.5%", 200 * time.Millisecond, 20, .005}, {"跨国，丢 2%", 200 * time.Millisecond, 20, .02},
	{"跨国 5 Mbps，丢 0.5%", 200 * time.Millisecond, 5, .005}, {"慢，丢 1%", 200 * time.Millisecond, 2, .01}, {"很慢，丢 1%", 300 * time.Millisecond, .5, .01},
}

// TestFar 量直连在远距离、有丢包时每秒能传多少，以及像传画面那样每秒发 30 次时要多久才到。HOP_FAR=1 时才跑，结果只供比较
func TestFar(t *testing.T) {
	if os.Getenv("HOP_FAR") == "" {
		t.Skip("设 HOP_FAR=1 才跑")
	}
	for _, c := range farCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			a, b := farPair(t, c.rtt/2, max(150*time.Millisecond, time.Duration(3e8/c.mbps)), c.mbps*125000, c.loss)
			var mu sync.Mutex
			got, lags := 0, []time.Duration(nil)
			go b.pump(func(p []byte) {
				mu.Lock()
				defer mu.Unlock()
				if got += len(p); p[0] == 1 {
					lags = append(lags, time.Since(time.Unix(0, int64(binary.BigEndian.Uint64(p[1:]))))-c.rtt/2)
				}
			}, func() {})
			for x, end := make([]byte, min(chunk, int(c.mbps*125000*.3/30))), time.Now().Add(15*time.Second); time.Now().Before(end); time.Sleep(time.Second / 30) { // 用掉三成带宽
				x[0] = 1
				binary.BigEndian.PutUint64(x[1:], uint64(time.Now().UnixNano()))
				if a.Write(x) != nil {
					return
				}
			}
			time.Sleep(2 * time.Second)
			mu.Lock()
			slices.Sort(lags)
			n := len(lags)
			t.Logf("%s：每秒 30 次：比网络多花 %d 毫秒，最慢的 5%% 超过 %d，最慢 %d", c.name, lags[n/2].Milliseconds(), lags[n*95/100].Milliseconds(), lags[n-1].Milliseconds())
			got = 0
			mu.Unlock()
			go func() {
				for x := make([]byte, chunk); a.Write(x) == nil; {
				}
			}()
			s := ""
			for range 4 {
				time.Sleep(4 * time.Second)
				mu.Lock()
				s += fmt.Sprintf(" %.1f", float64(got)*8/4e6)
				got = 0
				mu.Unlock()
			}
			t.Log(c.name + "：一直传，每 4 秒平均 Mbps：" + s)
		})
	}
}
