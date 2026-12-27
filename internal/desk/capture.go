package desk

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"log"
	"math"
	"os"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"github.com/lyibai/hophome/internal/codec"
	"github.com/lyibai/hophome/internal/platform"
	"github.com/lyibai/hophome/internal/wire"
)

func (d *desktop) ack(seq uint32) {
	now := time.Now()
	d.mu.Lock()
	s, ok := d.flight[seq]
	if ok {
		delete(d.flight, seq)
		d.fbytes -= s.bytes
		rtt := now.Sub(s.at)
		if now.Sub(d.rttAt) > 10*time.Second {
			d.ackRTT, d.rttAt = [2]time.Duration{0, d.ackRTT[0]}, now
		}
		if s.bytes < 3000 && (d.ackRTT[0] == 0 || rtt < d.ackRTT[0]) { // 大的帧本身要传一阵，算进来会把带宽估高
			d.ackRTT[0] = max(rtt, time.Millisecond)
		}
		// 瓶颈带宽 = 这一帧的字节数 ÷ 它独占链路的时间；链路开始传它的时刻 = max(上一帧确认, 发送+最小往返)
		start := s.at.Add(d.rtt())
		if d.lastAck.After(start) {
			start = d.lastAck
		}
		d.lastAck = now
		if svc := now.Sub(start).Seconds(); s.bytes >= 3000 {
			if svc < 0.003 { // 传得太快测不准：说明带宽远大于估计，逐步探高
				d.bw *= 1.15
			} else {
				d.bw = d.bw*0.75 + float64(s.bytes)/svc*0.25
			}
		}
		d.bw = math.Min(math.Max(d.bw, 6_000), 40_000_000)
	}
	d.mu.Unlock()
	if ok {
		d.kick()
	}
}

// rtt 一帧除去传输本身要多久才有回音：线路的往返，加上对方解码和画出来。
// 不能定死一个数：估小了，远处的电脑会被当成带宽很小；估大了，路上会排起长队
func (d *desktop) rtt() time.Duration {
	r := d.ackRTT[0]
	if o := d.ackRTT[1]; r == 0 || o != 0 && o < r {
		r = o
	}
	if l, ok := d.conn.(Line); ok {
		if v := l.RTT(); v > 0 { // 刚换线路时，以前量到的不算数
			if r == 0 {
				r = v + 10*time.Millisecond
			}
			r = max(v, min(r, v+v/4+40*time.Millisecond))
		}
	}
	if r == 0 {
		return 80 * time.Millisecond
	}
	return r
}

func (d *desktop) canSend() bool {
	if d.hidden {
		return false
	}
	if len(d.flight) == 0 {
		return true
	}
	for _, s := range d.flight { // 超过 5 秒没确认：视为链路重置，避免卡死
		if time.Since(s.at) > 5*time.Second {
			d.flight, d.fbytes = map[uint32]sent{}, 0
			return true
		}
	}
	rtt := d.rtt()
	bdp := d.bw*rtt.Seconds()*1.1 + math.Min(math.Max(d.bw*0.05, 3_000), 48_000)
	return len(d.flight) < max(12, int(rtt.Seconds()*float64(d.fps)*1.5)) && float64(d.fbytes) < bdp
}

func clampi(v, lo, hi int) int { return max(lo, min(hi, v)) }

func codecString(name string, w, h int) string {
	px := w * h
	if name == "jpeg" {
		return "jpeg"
	}
	p := 0
	if strings.HasSuffix(name, "444") {
		p = 1
	}
	if name[:3] == "av1" {
		lv := 8
		if px > 2359296 {
			lv = 12
		}
		if px > 8912896 {
			lv = 16
		}
		return fmt.Sprintf("av01.%d.%02dM.08", p, lv)
	}
	lv := 41
	if px > 2228224 {
		lv = 51
	}
	if px > 8912896 {
		lv = 61
	}
	if p == 1 {
		return fmt.Sprintf("vp09.01.%d.08.03", lv)
	}
	return fmt.Sprintf("vp09.00.%d.08", lv)
}

func (d *desktop) captureLoop() {
	runtime.LockOSThread() // 不解锁：线程的桌面归属已改变，退出时随 goroutine 销毁
	var (
		cap        *platform.Capture
		enc        *codec.Encoder
		prev       []byte
		dirty, bq  []byte
		sub        []byte // 变了的 16x16 小块
		sv         *saver
		seq        uint32
		q          = 34
		t0         = time.Now()
		last       time.Time // 上次发帧
		changed    time.Time // 上次画面变化
		speed      = 9
		encMs      float64
		refN       = 96
		refAt      time.Time // 上次清晰化
		chg        []int64   // 每块最近一次变化（毫秒）
		big        time.Time // 上次大面积变化
		hash       []uint64
		scenes     [codec.Slots]scene // 编码器里留着的历史画面
		slot       int
		reuse      int
		statAt     time.Time
		nextAt     time.Time
		cur        string
		curX, curY = -1, -1
		curAt      time.Time
		pend       bool
		keyAt      time.Time
		fails      int
		closed     bool
	)
	threads := clampi(runtime.NumCPU()-1, 1, 8)
	if runtime.NumCPU() <= 2 {
		threads = 2
	}
	d.kinds = map[uint64]bool{}
	defer func() {
		if enc != nil {
			enc.Close()
		}
		if cap != nil {
			cap.Close()
		}
	}()
	for d.ctx.Err() == nil {
		d.mu.Lock()
		reopen, disp, ok := d.reopen, d.disp, d.canSend()
		d.reopen = false
		tier, fps := tiers[d.tier], d.fps
		want, soft := d.want, d.soft
		bw := d.bw
		if d.limit > 0 {
			bw = math.Min(bw, d.limit)
		}
		limit := d.limit
		stat, tname := d.stat, d.tier
		if d.retier {
			d.retier, q = false, tier[0]
		}
		d.mu.Unlock()
		if time.Since(statAt) > time.Second {
			if stat {
				d.json(map[string]any{"t": "stat", "q": q, "bw": int(bw * 8 / 1000), "enc": math.Round(encMs*10) / 10, "sp": speed, "reuse": reuse})
			}
			statAt = time.Now()
			if s := shut(); s != closed { // 告诉对方为什么是黑的
				closed = s
				d.json(map[string]any{"t": "shut", "on": s})
			}
		}

		if reopen || cap == nil {
			if cap != nil {
				cap.Close()
				cap = nil
			}
			c, err := platform.OpenCapture(disp)
			if err != nil {
				if fails++; fails == 1 || fails%20 == 0 {
					d.json(map[string]any{"t": "err", "m": err.Error()})
				}
				d.sleep(300 * time.Millisecond)
				continue
			}
			fails = 0
			cap = c
			if enc != nil {
				enc.Close()
				enc = nil
			}
			prev = make([]byte, c.W*c.H*4)
			n := ((c.W + 63) / 64) * ((c.H + 63) / 64)
			dirty, bq, sub, sv = make([]byte, n), make([]byte, n), make([]byte, (c.W+15)/16*((c.H+15)/16)), newSaver(c.W, c.H)
			chg, hash, scenes, slot, seq = make([]int64, n), make([]uint64, n), [codec.Slots]scene{}, 0, 0
			for _, k := range []string{want, "vp9-420", "jpeg"} {
				cur = k
				if k == "jpeg" {
					break
				}
				if enc, err = codec.Open(k, c.W, c.H, threads, speed); err == nil {
					if soft {
						enc.Light()
					}
					break
				}
			}
			d.mu.Lock()
			d.ox, d.oy, d.w, d.h, d.needKey = c.X, c.Y, c.W, c.H, true
			d.flight, d.fbytes = map[uint32]sent{}, 0
			d.mu.Unlock()
			d.kinds = map[uint64]bool{}
			host, _ := os.Hostname()
			d.json(map[string]any{"t": "info", "w": c.W, "h": c.H, "codec": codecString(cur, c.W, c.H), "name": cur, "cap": c.Kind, "displays": platform.Displays(), "display": disp, "host": host, "os": runtime.GOOS, "ro": d.opts.ViewOnly, "sas": d.opts.SAS && !d.opts.ViewOnly})
		}
		if !ok || time.Until(nextAt) > 80*time.Millisecond {
			d.sleep(15 * time.Millisecond)
			continue
		}
		if gap := time.Second/time.Duration(fps) - time.Since(last); gap > time.Millisecond && !last.IsZero() {
			time.Sleep(gap)
		}
		wait := 40
		if pend {
			wait = 5
		}
		// 画面一直在动时，每 400 毫秒让出一帧给别处的清晰化（不取新画面，变化留到下一帧一起取）
		r, ptr, stride := 0, unsafe.Pointer(nil), 0
		if t := time.Now(); seq == 0 || t.Sub(changed) > 140*time.Millisecond || t.Sub(refAt) < 400*time.Millisecond || !stale(bq, chg, sv.goal(tier, t.UnixMilli()), t.UnixMilli()) {
			r, ptr, stride = cap.Next(wait)
		}
		if r < 0 {
			d.mu.Lock()
			d.reopen = true
			d.mu.Unlock()
			time.Sleep(30 * time.Millisecond)
			continue
		}
		if c := cap.Cursor(); c.RGBA != nil || c.X != curX || c.Y != curY {
			if c.RGBA != nil {
				d.sendCursor(c)
			}
			if (c.X != curX || c.Y != curY) && time.Since(curAt) > 90*time.Millisecond {
				curX, curY, curAt = c.X, c.Y, time.Now()
				d.json(map[string]any{"t": "cur", "x": c.X, "y": c.Y, "v": c.Visible})
			}
		}
		now := time.Now()
		n := 0
		if r == 1 {
			n = codec.Diff(ptr, stride, prev, cap.W, cap.H, dirty, sub)
		} else {
			clear(dirty)
			clear(sub)
		}
		held := n
		sv.typed = now.UnixMilli()-d.keyed.Load() < 500
		n, freed := sv.calm(dirty, sub, cap.W, n, curX, curY, now.UnixMilli())
		if held > 0 && n == 0 { // 这一帧只有扣下的块
			time.Sleep(10 * time.Millisecond)
		}
		d.mu.Lock()
		key := d.needKey
		d.needKey = false
		d.mu.Unlock()
		coarse := 0
		if r == 1 && enc != nil && !key && tname != "max" {
			coarse = sv.coarse(prev, cap.W, cap.H, n, now.UnixMilli())
		}
		if key && r != 1 && enc != nil && seq == 0 {
			d.mu.Lock()
			d.needKey = true
			d.mu.Unlock()
			continue
		}
		if n > 0 && enc != nil && now.Sub(keyAt) > 5*time.Minute { // 定期关键帧，画面万一出错能自己恢复
			key = true
		}
		refine := false
		useq := q
		ms := now.UnixMilli()
		var src []byte // 源画面变化的块（重新取色用）；编码的块由 mask 决定
		ref, dst := slot, slot
		if n > 0 || key {
			changed = now
			for i, v := range dirty {
				if v == 1 {
					chg[i] = ms
				}
			}
			if key {
				useq = clampi(max(q, tier[0]), 0, 60)
				if float64(cap.W*cap.H)/25 > bw { // 预计关键帧要传 1 秒以上：先糊后清
					useq = max(useq, 52)
				}
			} else if n > len(bq)/4 && now.Sub(last) > 250*time.Millisecond && float64(n*64*64)/25 > bw*0.3 { // 停顿后大面积变化（翻页、切窗口）
				useq = max(q, 48)
			} else if n <= 6 && len(bq) > 100 { // 小范围变化（打字、光标闪烁）直接给高清晰度，本来就没几个字节
				useq = clampi(min(q, tier[0]-8), tier[1], 60)
			} else if coarse > 0 {
				useq = max(q, min(q+coarse, 56))
			}
			if enc != nil && cur[:3] == "av1" {
				codec.Hash(prev, cap.W, cap.H, pick(key, nil, dirty), hash)
				if !key && n > max(8, len(bq)/10) {
					src = append([]byte(nil), dirty...)
					// 大面积变化：先看是不是回到了以前的某个画面，是就只编码与它不同的块
					best, bn := -1, n*6/10
					for i := range scenes {
						if s := &scenes[i]; i != slot && s.hash != nil {
							k := 0
							for j, v := range hash {
								if s.hash[j] != v {
									if k++; k >= bn {
										break
									}
								}
							}
							if k < bn {
								best, bn = i, k
							}
						}
					}
					if best >= 0 {
						ref, dst = best, best
						reuse++
						for j, v := range hash {
							dirty[j] = 0
							if scenes[best].hash[j] != v {
								dirty[j] = 1
							}
						}
						copy(bq, scenes[best].q)
						n = bn
						if bn <= len(bq)/10 {
							useq = clampi(min(q, tier[0]), tier[1], 60)
						}
					} else if n > len(bq)/5 && now.Sub(big) > 600*time.Millisecond {
						// 稳定过一阵的画面即将被换掉：留在原槽里，新画面写进最久没用的槽
						for i := range scenes {
							if i != slot && (dst == slot || scenes[i].at.Before(scenes[dst].at)) {
								dst = i
							}
						}
					}
					if n > len(bq)/5 || best >= 0 {
						big = now
					}
				}
			}
		} else {
			pend = false
		}
		fineq := sv.goal(tier, now.UnixMilli())
		// 清晰化：静止超过 140 毫秒的块分批补清。别处还在动（视频、滚动）也照样进行，文字区不必等视频停
		if n == 0 && !key && ref == slot { // ref 不同表示整屏回到旧画面，没有块要编码但必须发出去
			lag := 140 * time.Millisecond
			if now.Sub(changed) < lag {
				pend = true
				if now.Sub(refAt) < 120*time.Millisecond {
					continue
				}
				lag = 200 * time.Millisecond
			}
			k := 0
			for i, v := range bq {
				dirty[i] = 0
				if int(v) > fineq && k < refN && ms-chg[i] > lag.Milliseconds() {
					dirty[i] = 1
					k++
				}
			}
			if k == 0 {
				continue
			}
			refine, n, useq, pend, refAt = true, k, fineq, true, now
		}
		te := time.Now()
		var data, fine []byte
		isKey := key
		var err error
		if enc != nil {
			p, st := ptr, stride
			if freed { // 扣下的块取自已同步的画面
				p, st = unsafe.Pointer(&prev[0]), cap.W*4
			} else if r != 1 {
				p = nil
			}
			var mask []byte
			if fine = nil; !key {
				if mask = dirty; src == nil {
					src = dirty
				}
				if !refine && ref == slot || dst != ref {
					fine = sub
				}
			}
			data, isKey, err = enc.Encode(p, st, src, mask, fine, useq, key, ref, dst)
		} else {
			if key {
				for i := range dirty {
					dirty[i] = 1
				}
			}
			data = jpegTiles(prev, cap.W, cap.H, dirty, clampi(92-useq, 30, 90))
		}
		if err != nil {
			log.Printf("编码错误，重建编码器：%v", err)
			d.mu.Lock()
			d.reopen = true
			d.mu.Unlock()
			continue
		}
		if isKey {
			keyAt = now
			for i := range scenes { // 关键帧会清空全部参考槽
				scenes[i] = scene{}
			}
			dst = 0
		}
		slot = dst
		for i := range bq {
			if isKey || dirty[i] == 1 {
				if bq[i] = max(bq[i], byte(useq)); isKey || fine == nil { // 只编了一部分小块时，整块按差的算
					bq[i] = byte(useq)
				}
			}
		}
		if enc != nil && cur[:3] == "av1" {
			scenes[slot] = scene{append(scenes[slot].hash[:0], hash...), append(scenes[slot].q[:0], bq...), now}
		}
		if enc != nil && !refine && !isKey { // 编码跟不上帧率就换更快的档，富余再换回来
			encMs = encMs*0.9 + float64(time.Since(te).Milliseconds())*0.1
			if budget := 1000 / float64(fps); encMs > budget*0.85 && speed < 11 {
				speed++
				enc.SetSpeed(speed)
				encMs = budget * 0.5
			} else if encMs < budget*0.2 && speed > 8 && len(data) > 20000 {
				speed--
				enc.SetSpeed(speed)
				encMs = budget * 0.4
			}
		}
		if len(data) == 0 {
			continue
		}
		seq++
		buf := make([]byte, wire.VideoHead+len(data))
		buf[0] = wire.Video
		if isKey {
			buf[1] |= 1
		}
		if refine {
			buf[1] |= 2
		}
		binary.LittleEndian.PutUint32(buf[2:], seq)
		binary.LittleEndian.PutUint32(buf[6:], uint32(time.Since(t0).Milliseconds()))
		buf[10] = byte(useq)
		copy(buf[wire.VideoHead:], data)
		target := bw / float64(fps)
		d.mu.Lock()
		d.flight[seq] = sent{time.Now(), len(buf)}
		d.fbytes += len(buf)
		d.mu.Unlock()
		if refine {
			if per := float64(len(data)) / float64(n); per > 0 {
				refN = clampi(int(bw*0.08/per), 16, 2000)
			}
		} else if !isKey && n > 6 {
			// 按超出目标的倍数一步到位地降画质：弱网下若逐级降，帧间位移越积越大，反而更费流量
			if ratio := float64(len(data)) / target; ratio > 1.1 {
				q = min(q+max(1, int(8*math.Log2(ratio))), 58)
			} else if ratio < 0.6 && q > tier[0] {
				q -= max(1, (q-tier[0])/12)
			}
			if q < tier[0] {
				q = tier[0]
			}
		}
		last = now
		if limit > 0 { // 操作者限了速：按字节数排队，超出的时间不发新帧
			if nextAt.Before(now) {
				nextAt = now
			}
			nextAt = nextAt.Add(time.Duration(float64(len(buf)) / limit * 1e9))
		}
		if d.send(buf) != nil {
			return
		}
	}
}

// scene 编码器某个参考槽里的画面：每块内容指纹与已达到的清晰度
type scene struct {
	hash []uint64
	q    []byte
	at   time.Time
}

// stale 有没有「已经不动但还不够清晰」的块
func stale(bq []byte, chg []int64, want int, ms int64) bool {
	n := 0
	for i, v := range bq {
		if int(v) > want && ms-chg[i] > 200 {
			n++
		}
	}
	return n > 0
}

func pick(c bool, a, b []byte) []byte {
	if c {
		return a
	}
	return b
}

func (d *desktop) sleep(t time.Duration) {
	select {
	case <-d.wake:
	case <-time.After(t):
	case <-d.ctx.Done():
	}
}

func (d *desktop) sendCursor(c platform.Cursor) {
	if d.kinds[c.ID] && c.ID != 0 {
		d.json(map[string]any{"t": "cursor", "id": fmt.Sprint(c.ID)})
		return
	}
	if c.W <= 0 || c.H <= 0 || c.W*c.H*4 != len(c.RGBA) {
		return
	}
	im := &image.NRGBA{Pix: c.RGBA, Stride: c.W * 4, Rect: image.Rect(0, 0, c.W, c.H)}
	var b bytes.Buffer
	png.Encode(&b, im)
	d.kinds[c.ID] = true
	d.json(map[string]any{"t": "cursor", "id": fmt.Sprint(c.ID), "w": c.W, "h": c.H, "hx": c.HX, "hy": c.HY, "png": base64.StdEncoding.EncodeToString(b.Bytes())})
}

// jpegTiles 兜底方案（浏览器没有 WebCodecs 时）：每行相邻脏块合并成一张 JPEG。[x u16][y u16][len u32]数据…
func jpegTiles(p []byte, w, h int, dirty []byte, q int) []byte {
	bw := (w + 63) / 64
	var out bytes.Buffer
	for by := 0; by*64 < h; by++ {
		for bx := 0; bx < bw; bx++ {
			if dirty[by*bw+bx] == 0 {
				continue
			}
			e := bx
			for e < bw && dirty[by*bw+e] == 1 {
				e++
			}
			im := bgraImage(p, w, image.Rect(bx*64, by*64, min(e*64, w), min((by+1)*64, h)))
			var b bytes.Buffer
			jpeg.Encode(&b, im, &jpeg.Options{Quality: q})
			var hd [8]byte
			binary.LittleEndian.PutUint16(hd[:], uint16(bx*64))
			binary.LittleEndian.PutUint16(hd[2:], uint16(by*64))
			binary.LittleEndian.PutUint32(hd[4:], uint32(b.Len()))
			out.Write(hd[:])
			out.Write(b.Bytes())
			bx = e
		}
	}
	return out.Bytes()
}

func bgraImage(p []byte, w int, r image.Rectangle) *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := 0; y < r.Dy(); y++ {
		s := p[((r.Min.Y+y)*w+r.Min.X)*4:]
		o := im.Pix[y*im.Stride:]
		for x := 0; x < r.Dx()*4; x += 4 {
			o[x], o[x+1], o[x+2], o[x+3] = s[x+2], s[x+1], s[x], 255
		}
	}
	return im
}
