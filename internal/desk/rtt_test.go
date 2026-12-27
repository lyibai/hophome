package desk

import (
	"context"
	"testing"
	"time"
)

type farLine struct{ rtt time.Duration }

func (farLine) Send([]byte) error                    { return nil }
func (farLine) Recv(context.Context) ([]byte, error) { return nil, nil }
func (f farLine) RTT() time.Duration                 { return f.rtt }

// 线路很远时，带宽不能被低估
func TestFarBandwidth(t *testing.T) {
	const rtt, rate, frame = 300 * time.Millisecond, 1.25e6, 25_000
	d := &desktop{conn: farLine{rtt}, flight: map[uint32]sent{}, wake: make(chan struct{}, 1), bw: 400_000, fps: 30}
	d.flight[99] = sent{time.Now().Add(-rtt - 5*time.Millisecond), 500}
	d.ack(99)
	for i := range uint32(60) { // 每帧单独占用线路 20 毫秒，再过一个往返得到回音
		d.flight[i] = sent{time.Now().Add(-rtt - 20*time.Millisecond), frame}
		d.fbytes += frame
		d.lastAck = time.Time{}
		d.ack(i)
	}
	if d.bw < rate*.8 || d.bw > rate*1.5 {
		t.Fatalf("线路每秒 %.0f 字节，估计成 %.0f", float64(rate), d.bw)
	}
}
