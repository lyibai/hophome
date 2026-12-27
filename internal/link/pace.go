package link

import "time"

// pace 决定直连线路上同时能有多少没确认的数据。
//
// WebRTC 数据通道自带的办法是一丢包就减半，再慢慢加回来。距离远时一次来回要几百毫秒，
// 丢一点包就再也快不起来，直连反而比中继慢。这里改成看实际送达的速度和最短的往返时间：
// 路上只放「速度 × 往返」这么多，丢包本身不减速，也不会让路由器里排长队（和 BBR 的思路一样）。
type pace struct {
	sent, base uint64 // 一共写了多少；这一轮开始时对方确认了多少
	at         time.Time
	full       bool // 这一轮里有没有因为放满了而等过。没放满时量不出线路有多快
	rates      [10]float64
	round      int
	bw, best   float64 // 字节/秒
	flat, long int
	steady     bool
	low        lowest // 最短的往返
	mark       uint64 // 正在等这个位置的确认，用来量往返
	marked     time.Time
}

const firstWindow = 32 << 10

func (p *pace) rtt() time.Duration {
	if r := p.low.get(); r > 0 {
		return r
	}
	return 200 * time.Millisecond
}

// wrote 刚写进去 n 字节
func (p *pace) wrote(n int, now time.Time) {
	p.sent += uint64(n)
	if p.mark == 0 {
		p.mark, p.marked = p.sent, now
	}
}

// room 还有 waiting 字节没确认时，能不能再写 n 字节
func (p *pace) room(waiting uint64, n int, now time.Time) bool {
	acked := p.sent - min(waiting, p.sent)
	if p.mark > 0 && acked >= p.mark {
		r := max(now.Sub(p.marked), time.Millisecond)
		p.low.add(r, now)
		if l := p.rtt(); p.bw > 0 && r > l+l/4+20*time.Millisecond { // 开始排队了，说明已经到了线路的上限。偶尔一次可能只是对方晚了点回
			if p.long++; p.long > 1 {
				p.steady = true
			}
		} else {
			p.long = 0
		}
		p.mark = 0
	}
	if waiting == 0 { // 刚才闲着，从现在重新量
		p.base, p.at, p.full = acked, now, false
		return true
	}
	if d := now.Sub(p.at); d >= max(p.rtt(), 10*time.Millisecond) {
		r := float64(acked-p.base) / d.Seconds()
		if p.full || r > p.bw {
			if p.steady && r > p.bw*1.2 { // 线路变快了，重新翻倍往上试
				p.steady, p.flat, p.long = false, 0, 0
			}
			p.round++
			p.rates[p.round%len(p.rates)] = r
			p.bw = 0
			for _, v := range p.rates {
				p.bw = max(p.bw, v)
			}
			if r > p.best*1.25 {
				p.best, p.flat = r, 0
			} else if p.flat++; p.flat >= 3 {
				p.steady = true
			}
		}
		p.base, p.at, p.full = acked, now, false
	}
	if float64(waiting)+float64(n)/2 <= p.window() {
		return true
	}
	p.full = true
	return false
}

func (p *pace) window() float64 {
	if p.bw == 0 {
		return firstWindow
	}
	gain := 1.0
	switch {
	case !p.steady: // 刚开始，每个来回翻一倍，直到不再变快
		return max(firstWindow, 2*p.bw*p.rtt().Seconds())
	case p.round%8 == 0: // 隔一阵多放一点，看线路是不是变快了
		gain = 1.25
	case p.round%8 == 1: // 再少放一点，把刚才排的队清掉
		gain = .7
	}
	return gain*p.bw*p.rtt().Seconds() + chunk // 多留一片的余地：一片很大，对方又常常攒几个包才回一次，卡得太死会越量越慢
}
