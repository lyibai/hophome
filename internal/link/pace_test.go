package link

import (
	"testing"
	"time"
)

// 按固定带宽和往返时间推演，不用真的等：放在路上的量应当接近「带宽 × 往返」，线路变慢以后也跟着降
func TestPace(t *testing.T) {
	var p pace
	const rtt = 200 * time.Millisecond
	type pkt struct {
		n    uint64
		back time.Time
	}
	now := time.Unix(1e9, 0)
	var fly []pkt
	var waiting uint64
	var free time.Time
	run := func(d time.Duration, rate float64) (sent uint64) {
		for end := now.Add(d); now.Before(end); now = now.Add(2 * time.Millisecond) {
			for len(fly) > 0 && !fly[0].back.After(now) {
				waiting -= fly[0].n
				fly = fly[1:]
			}
			for p.room(waiting, chunk, now) {
				if free.Before(now) {
					free = now
				}
				free = free.Add(time.Duration(chunk / rate * 1e9))
				fly = append(fly, pkt{chunk, free.Add(rtt)})
				waiting += chunk
				sent += chunk
				p.wrote(chunk, now)
			}
		}
		return
	}
	check := func(what string, sent uint64, secs, rate float64) {
		t.Helper()
		if v := float64(sent) / secs; v < rate*.85 {
			t.Errorf("%s：线路每秒 %.0f 字节，只用到 %.0f", what, rate, v)
		}
		if bdp := rate * rtt.Seconds(); float64(waiting) > 2*bdp+2*chunk {
			t.Errorf("%s：路上放了 %d 字节，线路只装得下 %.0f", what, waiting, bdp)
		}
	}
	run(4*time.Second, 2.5e6)
	check("快的线路", run(10*time.Second, 2.5e6), 10, 2.5e6)
	run(8*time.Second, 2.5e5)
	check("变慢以后", run(10*time.Second, 2.5e5), 10, 2.5e5)
	run(8*time.Second, 2.5e6)
	check("又变快以后", run(10*time.Second, 2.5e6), 10, 2.5e6)
}

func TestLowest(t *testing.T) {
	var l lowest
	at := time.Unix(1e9, 0)
	l.add(200*time.Millisecond, at)
	l.add(900*time.Millisecond, at.Add(time.Second)) // 排队时量到的不算
	if l.get() != 200*time.Millisecond {
		t.Fatal(l.get())
	}
	for i := range 70 { // 真的换了更远的路，一分钟内认出来
		l.add(300*time.Millisecond, at.Add(time.Duration(i+2)*time.Second))
	}
	if l.get() != 300*time.Millisecond {
		t.Fatal(l.get())
	}
}
