// Package link 一次会话。会话可以同时有几条线路（中继、直连、经自己的另一台电脑），
// 由操作端按实测延迟选一条来发；线路断了就把没确认的内容从另一条补发，上层感觉不到。
package link

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/lyibai/hophome/internal/e2e"
)

const (
	chunk     = 16 << 10 // WebRTC 数据通道各家浏览器都能收的大小
	window    = 8 << 20  // 没确认的最多这么多，超过就让发送方等
	maxMsg    = 16 << 20
	maxQueue  = 32 << 20
	maxAhead  = 2048 // 提前到达的帧最多先存这么多
	fin       = 1    // 数据帧首字节：这条消息的最后一片
	inner     = 2    // 数据帧首字节：会话自己用的信令，不交给上层
	opPing    = 1
	opPong    = 2
	opAck     = 3
	opUse     = 4
	pingEvery = 2 * time.Second
	deadAfter = 8 * time.Second
)

var ErrClosed = errors.New("会话已断开")

// Pipe 一条线路：能收发完整的帧，顺序不变
type Pipe interface {
	Write([]byte) error
	Close()
}

type path struct {
	id     byte
	kind   string
	p      Pipe
	q      chan []byte
	done   chan struct{}
	once   sync.Once
	proved bool // 收到过这条线路上解得开的帧，说明另一头确实是对方
	seen   time.Time
	rtt    time.Duration
	low    lowest // 近来最短的往返：不含排队，可以当作线路本身的长度
}

func (p *path) stop() { p.once.Do(func() { close(p.done); p.p.Close() }) }

// Session 加密会话。OnPath 要在 Add 之前设好
type Session struct {
	OnPath func(kind string)

	c    *e2e.Crypt
	lead bool // 操作端：由它选线
	ctx  context.Context
	stop context.CancelCauseFunc

	smu   sync.Mutex // 保证一条消息的各片连续
	mu    sync.Mutex
	space *sync.Cond
	paths map[byte]*path
	cur   *path
	keep  map[uint64][]byte // 发出、还没确认
	base  uint64            // 对方已确认到这里（不含）
	next  uint64            // 下一个要发的
	size  int
	moved time.Time // 确认上次前进的时间

	want    uint64 // 等着收的下一帧
	ahead   map[uint64][]byte
	acked   uint64
	acc     []byte
	replays replay
	inq     [][]byte
	insz    int
	ready   chan struct{}
	proved  chan struct{} // 收到第一帧解得开的内容
	pOnce   sync.Once
	sig     chan json.RawMessage
}

func New(ctx context.Context, c *e2e.Crypt, lead bool) *Session {
	s := &Session{c: c, lead: lead, paths: map[byte]*path{}, keep: map[uint64][]byte{}, ahead: map[uint64][]byte{}, ready: make(chan struct{}, 1), proved: make(chan struct{}), moved: time.Now(), sig: make(chan json.RawMessage, 64)}
	s.ctx, s.stop = context.WithCancelCause(ctx)
	s.space = sync.NewCond(&s.mu)
	context.AfterFunc(s.ctx, func() {
		s.mu.Lock()
		for _, p := range s.paths {
			p.stop()
		}
		s.space.Broadcast()
		s.mu.Unlock()
	})
	go s.tick()
	return s
}

// Listen 开始处理信令，按收到的顺序一条条交给 f
func (s *Session) Listen(f func(json.RawMessage)) {
	go func() {
		for {
			select {
			case m := <-s.sig:
				f(m)
			case <-s.ctx.Done():
				return
			}
		}
	}()
}

func (s *Session) Done() <-chan struct{} { return s.ctx.Done() }
func (s *Session) Err() error            { return context.Cause(s.ctx) }
func (s *Session) Close(err error) {
	if err == nil {
		err = ErrClosed
	}
	s.stop(err)
}

// Proved 对方证明了自己此刻在线（不是有人重放旧的握手）
func (s *Session) Proved() <-chan struct{} { return s.proved }

// Add 加一条线路，返回收到帧时要调用的函数和线路断开时要调用的函数。第一条线路加进来就启用
func (s *Session) Add(id byte, kind string, p Pipe) (recv func([]byte), gone func()) {
	x := &path{id: id, kind: kind, p: p, q: make(chan []byte, 2048), done: make(chan struct{}), seen: time.Now()}
	s.mu.Lock()
	if s.ctx.Err() != nil {
		s.mu.Unlock()
		x.stop()
		return func([]byte) {}, func() {}
	}
	if old := s.paths[id]; old != nil {
		s.dropLocked(old)
	}
	s.paths[id] = x
	if s.cur == nil {
		s.cur = x
	}
	if s.lead {
		s.pingLocked(x)
	}
	s.mu.Unlock()
	go func() {
		for {
			select {
			case b := <-x.q:
				if x.p.Write(b) != nil {
					s.drop(x)
					return
				}
			case <-x.done:
				return
			}
		}
	}()
	return func(b []byte) { s.recv(x, b) }, func() { s.drop(x) }
}

func (s *Session) drop(x *path) { s.mu.Lock(); s.dropLocked(x); s.mu.Unlock() }

func (s *Session) dropLocked(x *path) {
	x.stop()
	if s.paths[x.id] != x {
		return
	}
	delete(s.paths, x.id)
	if s.cur == x {
		s.cur = nil
	}
	if s.cur == nil {
		s.switchLocked(s.bestLocked())
	}
	if s.cur == nil {
		s.stop(errors.New("所有线路都断了"))
		return
	}
	s.resendLocked() // 断掉的线路上可能还有没送到的
}

func (s *Session) resendLocked() {
	for n := s.base; n < s.next; n++ {
		if b := s.keep[n]; b != nil {
			s.putLocked(s.cur, b)
		}
	}
	s.moved = time.Now()
}

func (s *Session) putLocked(x *path, b []byte) {
	select {
	case x.q <- b:
	default: // 积压到这个程度说明线路已经不通
		go s.drop(x)
	}
}

func (s *Session) ctlLocked(x *path, p []byte) {
	if _, b, err := s.c.Seal(e2e.Ctl, p); err == nil {
		s.putLocked(x, b)
	}
}

func (s *Session) pingLocked(x *path) {
	s.ctlLocked(x, binary.BigEndian.AppendUint64([]byte{opPing, x.id}, uint64(time.Now().UnixNano())))
}

func score(x *path) time.Duration { // 差不多快的时候优先直连，其次自己的电脑，最后才用别人的中继
	if x.rtt == 0 { // 还没测出来
		return time.Minute
	}
	switch x.kind {
	case "direct":
		return x.rtt
	case "own":
		return x.rtt + 5*time.Millisecond
	}
	return x.rtt + 10*time.Millisecond
}

func (s *Session) bestLocked() (b *path) {
	for _, x := range s.paths {
		if x.proved && (b == nil || score(x) < score(b)) {
			b = x
		}
	}
	return
}

func (s *Session) switchLocked(x *path) {
	if x == nil || x == s.cur {
		return
	}
	s.cur = x
	if s.lead {
		s.ctlLocked(x, []byte{opUse, x.id})
	}
	if s.OnPath != nil {
		go s.OnPath(x.kind)
	}
}

func (s *Session) tick() {
	t := time.NewTicker(pingEvery)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
		}
		s.mu.Lock()
		for _, x := range s.paths {
			if time.Since(x.seen) > deadAfter {
				s.dropLocked(x)
				continue
			}
			s.pingLocked(x)
		}
		if b := s.bestLocked(); s.lead && s.cur != nil && b != nil && score(b)*100 < score(s.cur)*85 {
			s.switchLocked(b)
		}
		if s.cur != nil && s.base < s.next && time.Since(s.moved) > 4*time.Second { // 有人在路上丢帧
			s.resendLocked()
		}
		if s.want != s.acked && s.cur != nil {
			s.ackLocked()
		}
		s.mu.Unlock()
	}
}

func (s *Session) ackLocked() {
	s.acked = s.want
	s.ctlLocked(s.cur, binary.BigEndian.AppendUint64([]byte{opAck}, s.want))
}

func (s *Session) write(flag byte, b []byte) error {
	s.smu.Lock()
	defer s.smu.Unlock()
	for {
		n := min(len(b), chunk)
		f := flag
		if n == len(b) {
			f |= fin
		}
		s.mu.Lock()
		for s.size > window && s.ctx.Err() == nil {
			s.space.Wait()
		}
		if s.ctx.Err() != nil || s.cur == nil {
			s.mu.Unlock()
			return ErrClosed
		}
		seq, c, err := s.c.Seal(e2e.Data, append([]byte{f}, b[:n]...))
		if err != nil {
			s.mu.Unlock()
			s.Close(err)
			return err
		}
		if s.base == s.next {
			s.moved = time.Now()
		}
		s.next = seq + 1
		s.keep[seq] = c
		s.size += len(c)
		s.putLocked(s.cur, c)
		s.mu.Unlock()
		if b = b[n:]; len(b) == 0 {
			return nil
		}
	}
}

// Send 发一条消息；没确认的太多时会等
func (s *Session) Send(b []byte) error { return s.write(0, b) }

// Signal 发一条会话自己用的信令
func (s *Session) Signal(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.write(inner, b)
}

// Recv 收一条消息
func (s *Session) Recv(ctx context.Context) ([]byte, error) {
	for {
		s.mu.Lock()
		if len(s.inq) > 0 {
			b := s.inq[0]
			s.inq = s.inq[1:]
			s.insz -= len(b)
			s.mu.Unlock()
			return b, nil
		}
		s.mu.Unlock()
		select {
		case <-s.ready:
		case <-s.ctx.Done():
			return nil, s.Err()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (s *Session) recv(x *path, b []byte) {
	kind, seq, p, err := s.c.Open(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil { // 有人动过手脚：不猜、不忽略，扔掉这条线路。它是唯一的一条时，会话随之断开
		if s.paths[x.id] == x && len(s.paths) == 1 {
			s.stop(err)
		} else {
			s.dropLocked(x)
		}
		return
	}
	if x.seen = time.Now(); !x.proved {
		if x.proved = true; !s.lead { // 早点测出往返时间，发画面时要靠它估算带宽
			s.pingLocked(x)
		}
	}
	s.pOnce.Do(func() { close(s.proved) })
	if kind == e2e.Ctl {
		if s.replays.fresh(seq) {
			s.ctl(x, p)
		}
		return
	}
	if seq < s.want || s.ahead[seq] != nil || len(p) == 0 { // 换线补发会重复，丢掉多的
		return
	}
	if seq > s.want+maxAhead {
		s.stop(errors.New("缺的数据太多"))
		return
	}
	s.ahead[seq] = p
	for {
		p := s.ahead[s.want]
		if p == nil {
			break
		}
		delete(s.ahead, s.want)
		s.want++
		if s.acc = append(s.acc, p[1:]...); len(s.acc) > maxMsg {
			s.stop(errors.New("消息太大"))
			return
		}
		if p[0]&fin != 0 {
			m := s.acc
			s.acc = nil
			if p[0]&inner != 0 {
				select {
				case s.sig <- m:
				default:
					s.stop(errors.New("信令太多"))
				}
				continue
			}
			if s.insz += len(m); s.insz > maxQueue {
				s.stop(errors.New("积压太多"))
				return
			}
			s.inq = append(s.inq, m)
			select {
			case s.ready <- struct{}{}:
			default:
			}
		}
	}
	if s.want-s.acked >= 32 && s.cur != nil {
		s.ackLocked()
	}
}

func (s *Session) ctl(x *path, p []byte) {
	switch {
	case len(p) == 10 && p[0] == opPing && p[1] == x.id:
		s.ctlLocked(x, append([]byte{opPong}, p[1:]...))
	case len(p) == 10 && p[0] == opPong && p[1] == x.id:
		if d := time.Duration(time.Now().UnixNano() - int64(binary.BigEndian.Uint64(p[2:]))); d >= 0 && d < time.Minute {
			d = max(d, time.Microsecond)   // Windows 的时钟较粗，很近时会测出 0，和「还没测」分不清
			if x.rtt == 0 || d < x.rtt/2 { // 第一个来回可能压在还没接通的线路上，慢得多，不能让它拖累后面的
				x.rtt = d
			}
			x.rtt = (x.rtt*3 + d) / 4
			x.low.add(d, time.Now())
		}
	case len(p) == 9 && p[0] == opAck:
		n := binary.BigEndian.Uint64(p[1:])
		if n > s.next {
			return
		}
		if n > s.base {
			s.moved = time.Now()
		}
		for ; s.base < n; s.base++ {
			s.size -= len(s.keep[s.base])
			delete(s.keep, s.base)
		}
		s.space.Broadcast()
	case len(p) == 2 && p[0] == opUse && p[1] == x.id && !s.lead:
		s.switchLocked(x)
	}
}

// RTT 正在用的线路本身的往返时间，不含排队；还没测出来时是 0
func (s *Session) RTT() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == nil {
		return 0
	}
	return s.cur.low.get()
}

// lowest 最近半分钟到一分钟里的最小值
type lowest struct {
	now, old time.Duration
	since    time.Time
}

func (l *lowest) add(d time.Duration, t time.Time) {
	if t.Sub(l.since) > 30*time.Second {
		l.old, l.now, l.since = l.now, 0, t
	}
	if l.now == 0 || d < l.now {
		l.now = d
	}
}
func (l *lowest) get() time.Duration {
	if l.now == 0 || l.old != 0 && l.old < l.now {
		return l.old
	}
	return l.now
}

// Path 正在用的线路和实测往返时间
func (s *Session) Path() (kind string, rtt time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == nil {
		return "", 0
	}
	return s.cur.kind, s.cur.rtt
}

// replay 记住最近收到过的序号，同一帧只认一次
type replay struct {
	top  uint64 // 见过的最大序号 + 1
	bits [32]uint64
}

func (r *replay) fresh(n uint64) bool {
	const size = 32 * 64
	if n+size < r.top {
		return false
	}
	for ; r.top <= n; r.top++ {
		if n-r.top >= size { // 跳得很远，之前的都作废
			r.bits, r.top = [32]uint64{}, n-size+1
		}
		r.bits[r.top/64%32] &^= 1 << (r.top % 64)
	}
	w, b := &r.bits[n/64%32], uint64(1)<<(n%64)
	if *w&b != 0 {
		return false
	}
	*w |= b
	return true
}
