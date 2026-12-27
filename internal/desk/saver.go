package desk

import (
	"github.com/lyibai/hophome/internal/codec"
	"math"
)

// saver 按「人看得见多少」分配流量：
//   - 滚得越快，新露出来的内容编得越粗，慢下来和停下后由清晰化补上——快速划过的文字本来就看不清；
//   - 角落里一直在动的小块（加载圈、闪烁的广告、跳动的数字）降到每秒 8 次，不跟主画面抢；鼠标附近的不降，大面积的（视频）也不降。
type saver struct {
	bw         int
	heat       []float64 // 每块最近一秒左右变了多少次
	at         []int64
	hold, hsub []byte // 先不发的块，与其中变了的小块
	holdAt     int64
	rows, old  []uint64
	rowsAt     int64
	v          float64 // 滚动速度，像素/秒
	typed      bool    // 刚按过键：扣下的块快点发，打的字可能就在里面
	moved      int64   // 上次滚动是什么时候
	seen       map[uint64]int
}

const (
	hotRate   = 12  // 一秒变这么多次以上算「一直在动」。连续打字、光标闪烁都到不了
	holdMs    = 125 // 一直在动的小块多久发一次
	slowPx    = 600 // 这个速度以下还能看清字，不降画质
	maxCoarse = 14
)

func newSaver(w, h int) *saver {
	bw, bh := (w+63)/64, (h+63)/64
	return &saver{bw: bw, heat: make([]float64, bw*bh), at: make([]int64, bw*bh), hold: make([]byte, bw*bh), hsub: make([]byte, (w+15)/16*((h+15)/16)), rows: make([]uint64, h), old: make([]uint64, h), seen: map[uint64]int{}}
}

// calm 把一直在动的小块先扣下，到时间再一起放出来；返回这一帧要编码的块数，以及有没有放出之前扣下的
func (s *saver) calm(dirty, sub []byte, w, n, mx, my int, ms int64) (int, bool) {
	sw, hot := (w+15)/16, 0
	for i, v := range dirty {
		h := 0.0
		if s.at[i] > 0 {
			h = s.heat[i] * math.Exp(-float64(ms-s.at[i])/1000)
		}
		if v == 1 {
			s.heat[i], s.at[i] = h+1, ms
			h++
		}
		if h > hotRate {
			hot++
		}
	}
	each := func(i int, f func(int)) {
		for y := i / s.bw * 4; y < i/s.bw*4+4 && y*sw < len(sub); y++ {
			for x := i % s.bw * 4; x < min(sw, i%s.bw*4+4); x++ {
				f(y*sw + x)
			}
		}
	}
	if hot > 0 && hot <= max(4, len(dirty)*6/100) && n <= len(dirty)/6 {
		for i, v := range dirty {
			if v == 0 || s.heat[i] <= hotRate || (abs(i%s.bw-mx/64) <= 1 && abs(i/s.bw-my/64) <= 1) {
				continue
			}
			if s.holdAt == 0 {
				s.holdAt = ms
			}
			dirty[i], s.hold[i] = 0, 1
			n--
			each(i, func(k int) { s.hsub[k] |= sub[k]; sub[k] = 0 })
		}
	}
	if s.holdAt == 0 || (ms-s.holdAt < s.wait() && n <= len(dirty)/6) {
		return n, false
	}
	for i, v := range s.hold {
		if v == 1 {
			if dirty[i] == 0 {
				dirty[i] = 1
				n++
			}
			s.hold[i] = 0
			each(i, func(k int) { sub[k] |= s.hsub[k]; s.hsub[k] = 0 })
		}
	}
	s.holdAt = 0
	return n, true
}

// coarse 看这一帧比上一帧滚动了多少，返回画质可以降几级
func (s *saver) coarse(p []byte, w, h, n int, ms int64) int {
	if n < len(s.heat)/6 {
		s.v, s.rowsAt = 0, 0
		return 0
	}
	s.rows, s.old = s.old, s.rows
	codec.Rows(p, w, h, s.rows)
	dt := ms - s.rowsAt
	s.rowsAt = ms
	if dt <= 0 || dt > 200 {
		s.v = 0
		return 0
	}
	clear(s.seen)
	for y, k := range s.old {
		if _, dup := s.seen[k]; dup || k == 0 {
			s.seen[k] = -1 // 重复的行说明不了问题
		} else {
			s.seen[k] = y
		}
	}
	vote, all, best, bn := map[int]int{}, 0, 0, 0
	for y, k := range s.rows {
		if k == 0 {
			continue
		}
		all++
		if o, ok := s.seen[k]; ok && o >= 0 {
			if vote[o-y]++; vote[o-y] > bn {
				best, bn = o-y, vote[o-y]
			}
		}
	}
	if all > 0 && bn*4 > all {
		if s.v = math.Abs(float64(best)) * 1000 / float64(dt); best != 0 {
			s.moved = ms
		}
	} else {
		s.v *= .6
	}
	return clampi(int((s.v*1080/float64(h)-slowPx)/110), 0, maxCoarse)
}

func (s *saver) wait() int64 {
	if s.typed {
		return holdMs / 3
	}
	return holdMs
}

// goal 停下来以后补到多清晰。刚滚动完先补到能看清，稳住一会儿再补到最清晰：一边滚一边找东西时，每停一下都补满，多半白补
func (s *saver) goal(tier [2]int, ms int64) int {
	if ms-s.moved < 450 {
		return tier[0]
	}
	return tier[1]
}

func abs(v int) int { return max(v, -v) }
