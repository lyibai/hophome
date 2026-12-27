package desk

import "testing"

func TestSaver(t *testing.T) {
	const w, h = 1920, 1080
	s, n := newSaver(w, h), 30*17
	d, sub := make([]byte, n), make([]byte, 120*68)
	sent, last := 0, 0
	for f := 0; f < 90; f++ { // 角落里每帧都在变的小块：先照发，认出来以后每秒约 8 次
		clear(d)
		clear(sub)
		d[200], sub[200/30*4*120+200%30*4] = 1, 1
		k, _ := s.calm(d, sub, w, 1, 100, 100, int64(1000+f*33))
		if k > 0 && f >= 30 {
			sent++
			if d[200] != 1 || sub[200/30*4*120+200%30*4] != 1 {
				t.Fatal("放出来的块不对")
			}
		}
		last = 1000 + f*33
	}
	if sent < 10 || sent > 18 {
		t.Fatalf("两秒发了 %d 次", sent)
	}
	clear(d)
	clear(sub)
	if k, freed := s.calm(d, sub, w, 0, 100, 100, int64(last+200)); s.holdAt == 0 && k > 0 && !freed {
		t.Fatal("停下来以后最后一次变化没有发出去")
	}
	for _, v := range s.hold {
		if v != 0 {
			t.Fatal("还有扣着没发的块")
		}
	}
	s = newSaver(w, h)
	for f := 0; f < 60; f++ { // 鼠标就在旁边，或者面积大（视频），不降
		clear(d)
		d[200] = 1
		if k, _ := s.calm(d, sub, w, 1, 200%30*64, 200/30*64, int64(1000+f*33)); k != 1 {
			t.Fatal("鼠标附近的不该降频")
		}
	}
	page := make([]byte, w*4*4000)
	for y := 0; y < 4000; y++ {
		for x := 0; x < w; x++ {
			page[(y*w+x)*4] = byte((x*7 + y*y*31 + x*y) >> 3)
		}
	}
	s = newSaver(w, h)
	run := func(px int) (q int) {
		for f := 0; f < 5; f++ {
			q = s.coarse(page[f*px*w*4:], w, h, n, int64(1000+f*33+px*1000))
		}
		return
	}
	if a, b := run(10), run(90); a != 0 || b < 10 {
		t.Fatalf("慢滚 %d 快滚 %d", a, b)
	}
}
