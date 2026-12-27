package link

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/datachannel"
	"github.com/pion/webrtc/v4"
)

/* ---- 经中继的 WebSocket ---- */

type wsPipe struct {
	ctx context.Context
	ws  *websocket.Conn
}

func WS(ctx context.Context, ws *websocket.Conn) Pipe { return wsPipe{ctx, ws} }
func (p wsPipe) Write(b []byte) error {
	c, done := context.WithTimeout(p.ctx, 20*time.Second)
	defer done()
	return p.ws.Write(c, websocket.MessageBinary, b)
}
func (p wsPipe) Close() { go p.ws.Close(websocket.StatusNormalClosure, "") }

// Pump 不断收帧，直到线路断开
func Pump(ctx context.Context, ws *websocket.Conn, recv func([]byte), gone func()) {
	defer gone()
	for {
		t, b, err := ws.Read(ctx)
		if err != nil {
			return
		}
		if t == websocket.MessageBinary {
			recv(b)
		}
	}
}

/* ---- 直连的 WebRTC 数据通道 ---- */

const (
	highWater = 1 << 20
	frameMax  = 64 << 10
)

type dcPipe struct {
	pc   *webrtc.PeerConnection
	dc   *webrtc.DataChannel
	raw  datachannel.ReadWriteCloser
	wmu  sync.Mutex
	pace pace
	done chan struct{}
	once sync.Once
}

func (n *Net) newPC(stun []string) (*webrtc.PeerConnection, error) {
	cfg := webrtc.Configuration{}
	if len(stun) > 0 {
		cfg.ICEServers = []webrtc.ICEServer{{URLs: stun}}
	}
	return n.make().NewPeerConnection(cfg)
}

func (p *dcPipe) Write(b []byte) error {
	p.wmu.Lock()
	defer p.wmu.Unlock()
	left, since := p.dc.BufferedAmount(), time.Now()
	for ; left > highWater || !p.pace.room(left, len(b), time.Now()); time.Sleep(2 * time.Millisecond) {
		select {
		case <-p.done:
			return ErrClosed
		default:
		}
		n := p.dc.BufferedAmount()
		if n < left {
			since = time.Now()
		}
		if left = n; time.Since(since) > 20*time.Second {
			return errors.New("线路堵住了")
		}
	}
	_, err := p.raw.Write(b)
	p.pace.wrote(len(b), time.Now())
	return err
}
func (p *dcPipe) Close() { p.once.Do(func() { close(p.done); go p.pc.Close() }) }

func (p *dcPipe) pump(recv func([]byte), gone func()) {
	defer gone()
	b := make([]byte, frameMax)
	for {
		n, err := p.raw.Read(b)
		if err != nil {
			return
		}
		recv(append([]byte(nil), b[:n]...))
	}
}

// open 数据通道通了以后交给 f；断了会自动关掉
func open(pc *webrtc.PeerConnection, dc *webrtc.DataChannel, f func(*dcPipe)) {
	p := &dcPipe{pc: pc, dc: dc, done: make(chan struct{})}
	dc.OnOpen(func() {
		raw, err := dc.Detach()
		if err != nil {
			pc.Close()
			return
		}
		p.raw = raw
		f(p)
	})
}

func (n *Net) gather(ctx context.Context, pc *webrtc.PeerConnection, d webrtc.SessionDescription) (string, error) {
	done := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(d); err != nil {
		return "", err
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second): // 有的网卡一直等不到结果，先用已经拿到的
	case <-ctx.Done():
		return "", ctx.Err()
	}
	sdp := pc.LocalDescription().SDP
	if n.open != nil {
		sdp = n.open(sdp)
	}
	return sdp, nil
}

// giveUp 过了时间还没连上就收掉
func giveUp(pc *webrtc.PeerConnection, opened <-chan struct{}) {
	go func() {
		select {
		case <-opened:
		case <-time.After(30 * time.Second):
			pc.Close()
		}
	}()
}

func (n *Net) answer(ctx context.Context, sdp string, stun []string, f func(*dcPipe)) (string, *webrtc.PeerConnection, error) {
	pc, err := n.newPC(stun)
	if err != nil {
		return "", nil, err
	}
	ok := make(chan struct{})
	var once sync.Once
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		once.Do(func() { open(pc, dc, func(p *dcPipe) { close(ok); f(p) }) })
	})
	giveUp(pc, ok)
	if err = pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: sdp}); err != nil {
		pc.Close()
		return "", nil, err
	}
	a, err := pc.CreateAnswer(nil)
	if err == nil {
		sdp, err = n.gather(ctx, pc, a)
	}
	if err != nil {
		pc.Close()
		return "", nil, err
	}
	return sdp, pc, nil
}

// Answer 应答一次直连请求，连通后把它加进会话。请求本身是从加密会话里收到的，中继改不了
func (n *Net) Answer(ctx context.Context, s *Session, id byte, kind, sdp string, stun []string) (string, error) {
	a, _, err := n.answer(ctx, sdp, stun, func(p *dcPipe) {
		recv, gone := s.Add(id, kind, p)
		go p.pump(recv, gone)
	})
	return a, err
}

// Offer 发起直连，返回请求和收到应答后要调用的函数
func (n *Net) Offer(ctx context.Context, stun []string, f func(Pipe, func(recv func([]byte), gone func()))) (string, func(string) error, error) {
	return n.offer(ctx, stun, func(p *dcPipe) { f(p, func(r func([]byte), g func()) { go p.pump(r, g) }) })
}

func (n *Net) offer(ctx context.Context, stun []string, f func(*dcPipe)) (string, func(string) error, error) {
	pc, err := n.newPC(stun)
	if err != nil {
		return "", nil, err
	}
	ok := make(chan struct{})
	dc, err := pc.CreateDataChannel("hop", nil)
	if err != nil {
		pc.Close()
		return "", nil, err
	}
	open(pc, dc, func(p *dcPipe) { close(ok); f(p) })
	giveUp(pc, ok)
	o, err := pc.CreateOffer(nil)
	if err != nil {
		pc.Close()
		return "", nil, err
	}
	sdp, err := n.gather(ctx, pc, o)
	if err != nil {
		pc.Close()
		return "", nil, err
	}
	return sdp, func(a string) error {
		return pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: a})
	}, nil
}

/* ---- 给自己中转：这台电脑夹在操作端和另一台电脑中间，只搬密文 ---- */

const maxBridges = 4

type Bridges struct {
	ICE []string
	Net *Net
	mu  sync.Mutex
	m   map[byte]*bridge
	end bool
}

type bridge struct {
	a, b   *dcPipe
	finish func(string) error
	mu     sync.Mutex
	dead   bool
}

func (g *bridge) join(set func()) {

	g.mu.Lock()
	defer g.mu.Unlock()
	set()
	if g.dead {
		g.closeLocked()
	} else if g.a != nil && g.b != nil {
		for _, x := range [][2]*dcPipe{{g.a, g.b}, {g.b, g.a}} {
			go func() {
				b := make([]byte, frameMax)
				var err error
				for n := 0; err == nil; {
					if n, err = x[0].raw.Read(b); err == nil {
						err = x[1].Write(b[:n])
					}
				}
				if !errors.Is(err, io.EOF) {
					time.Sleep(50 * time.Millisecond)
				}
				g.close()
			}()
		}
	}
}
func (g *bridge) close() { g.mu.Lock(); g.closeLocked(); g.mu.Unlock() }
func (g *bridge) closeLocked() {
	g.dead = true
	for _, p := range []*dcPipe{g.a, g.b} {
		if p != nil {
			p.Close()
		}
	}
}

// Open 应答操作端，同时准备好给另一台电脑的请求；后者由操作端转交，所以两台电脑之间不需要配对
func (s *Bridges) Open(ctx context.Context, id byte, sdp string) (ans, off string, err error) {
	g := &bridge{}
	s.mu.Lock()
	if s.m == nil {
		s.m = map[byte]*bridge{}
	}
	if old := s.m[id]; old != nil {
		old.close()
		delete(s.m, id)
	}
	if s.end || len(s.m) >= maxBridges {
		s.mu.Unlock()
		return "", "", errors.New("太多了")
	}
	s.m[id] = g
	s.mu.Unlock()
	var fin func(string) error
	var e2 error
	done := make(chan struct{})
	go func() { // 两头同时准备，少等一半
		defer close(done)
		off, fin, e2 = s.Net.offer(ctx, s.ICE, func(p *dcPipe) { g.join(func() { g.b = p }) })
	}()
	ans, _, err = s.Net.answer(ctx, sdp, s.ICE, func(p *dcPipe) { g.join(func() { g.a = p }) })
	<-done
	s.mu.Lock()
	g.finish = fin
	s.mu.Unlock()
	return ans, off, errors.Join(err, e2)
}

func (s *Bridges) Finish(id byte, sdp string) {

	s.mu.Lock()
	var f func(string) error
	if g := s.m[id]; g != nil {
		f, g.finish = g.finish, nil
	}
	s.mu.Unlock()
	if f != nil {
		f(sdp)
	}
}

func (s *Bridges) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.end = true
	for _, g := range s.m {
		g.close()
	}
}
