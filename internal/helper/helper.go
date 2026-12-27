// Package helper 把一次会话交给另一个进程去做。
// Windows 上装成系统服务时，服务自己在后台，看不到屏幕，也不该用系统身份碰用户的文件，
// 所以画面交给屏幕所在会话里的进程，文件和终端交给用当前登录用户身份运行的进程。
// 两边只用一对管道，别的程序接不进来。
package helper

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lyibai/hophome/internal/desk"
	"github.com/lyibai/hophome/internal/files"
	"github.com/lyibai/hophome/internal/shell"
	"github.com/lyibai/hophome/internal/wire"
)

// Job 要做的事
type Job struct {
	What string    `json:"what"`           // desktop、files、shell、notify、lock
	Text string    `json:"text,omitempty"` // notify 要显示的话
	Desk desk.Opts `json:"desk"`
}

const (
	kData = 0
	kRTT  = 1
	limit = 64 << 20
)

var errPipe = errors.New("helper: closed")

func put(w *bufio.Writer, kind byte, b []byte) error {
	var h [5]byte
	h[0] = kind
	binary.BigEndian.PutUint32(h[1:], uint32(len(b)))
	w.Write(h[:])
	w.Write(b)
	return w.Flush()
}

func get(r io.Reader) (byte, []byte, error) {
	var h [5]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(h[1:])
	if n > limit {
		return 0, nil, errPipe
	}
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return h[0], b, err
}

// conn 帮手这一头的通道，和真正的会话用起来一样
type conn struct {
	mu  sync.Mutex
	w   *bufio.Writer
	in  chan []byte
	rtt atomic.Int64
}

func (c *conn) Send(b []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return put(c.w, kData, b)
}

func (c *conn) Recv(ctx context.Context) ([]byte, error) {
	select {
	case b, ok := <-c.in:
		if !ok {
			return nil, errPipe
		}
		return b, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *conn) RTT() time.Duration { return time.Duration(c.rtt.Load()) }

// Serve 帮手进程的全部工作：第一条是 Job，之后来回搬消息。管道断了就结束
func Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	_, b, err := get(r)
	if err != nil {
		return err
	}
	var j Job
	if err = json.Unmarshal(b, &j); err != nil {
		return err
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	c := &conn{w: bufio.NewWriter(w), in: make(chan []byte, 64)}
	go func() {
		defer stop()
		defer close(c.in)
		br := bufio.NewReader(r)
		for {
			k, b, err := get(br)
			if err != nil {
				return
			}
			if k == kRTT && len(b) == 8 {
				c.rtt.Store(int64(binary.BigEndian.Uint64(b)))
				continue
			}
			select {
			case c.in <- b:
			case <-ctx.Done():
				return
			}
		}
	}()
	switch j.What {
	case "desktop":
		desk.Run(ctx, c, j.Desk)
	case "files":
		files.Run(ctx, c)
	case "shell":
		(&shell.Keeper{}).Run(ctx, c, "")
	case "lock":
		return desk.Lock()
	case "notify":
		desk.Notify("HopHome", j.Text, false)
	}
	return nil
}

// Proc 一个正在运行的帮手
type Proc struct {
	In   io.WriteCloser
	Out  io.ReadCloser
	Kill func()
}

// Tell 让帮手做一件不用来回说话的事，等它做完
func Tell(p *Proc, j Job) error {
	defer p.Out.Close()
	defer p.Kill()
	defer p.In.Close()
	b, _ := json.Marshal(j)
	if err := put(bufio.NewWriter(p.In), kData, b); err != nil {
		return err
	}
	io.Copy(io.Discard, p.Out)
	return nil
}

// Run 把会话 s 交给帮手。start 启动一个；stale 说这个该换了（换了人登录）。
// 只有画面会重来：把对方说过的设置再说一遍，对方不会察觉
func Run(ctx context.Context, s desk.Conn, j Job, start func() (*Proc, error), stale func() bool) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	in := make(chan []byte, 64)
	go func() {
		defer stop()
		for {
			b, err := s.Recv(ctx)
			if err != nil {
				return
			}
			select {
			case in <- b:
			case <-ctx.Done():
				return
			}
		}
	}()
	said := memo{}
	for quick := 0; ; {
		t := time.Now()
		p, err := start()
		if err == nil {
			err = one(ctx, s, j, p, in, &said, stale)
		}
		if ctx.Err() != nil {
			return nil
		}
		if j.What != "desktop" {
			return err
		}
		if quick++; time.Since(t) > 10*time.Second {
			quick = 0
		}
		if quick > 5 {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Duration(quick) * 500 * time.Millisecond):
		}
	}
}

func one(ctx context.Context, s desk.Conn, j Job, p *Proc, in chan []byte, said *memo, stale func() bool) error {
	done := make(chan struct{})
	go func() { // 帮手说的话送给对方
		defer close(done)
		br := bufio.NewReaderSize(p.Out, 256<<10)
		for {
			_, b, err := get(br)
			if err != nil || s.Send(b) != nil {
				return
			}
		}
	}()
	var once sync.Once
	kill := func() { once.Do(p.Kill) }
	defer context.AfterFunc(ctx, func() { time.Sleep(5 * time.Second); kill() })() // 它不收消息时，下面会卡在写上
	defer func() {                                                                 // 先让它自己收尾（松开按着的键），不行再强行结束
		p.In.Close()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
		kill()
		p.Out.Close()
		<-done
	}()
	w := bufio.NewWriter(p.In)
	b, _ := json.Marshal(j)
	if err := put(w, kData, b); err != nil {
		return err
	}
	for _, b := range said.all() {
		if err := put(w, kData, b); err != nil {
			return err
		}
	}
	line, _ := s.(desk.Line)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		var err error
		select {
		case <-ctx.Done():
			return nil
		case <-done:
			return errPipe
		case b := <-in:
			if j.What == "desktop" {
				said.note(b)
			}
			err = put(w, kData, b)
		case <-tick.C:
			if stale() {
				return nil
			}
			if line != nil {
				err = put(w, kRTT, binary.BigEndian.AppendUint64(nil, uint64(line.RTT())))
			}
		}
		if err != nil {
			return err
		}
	}
}

// IsSAS 对方要按 Ctrl+Alt+Del
func IsSAS(b []byte) bool {
	var v struct{ T string }
	return len(b) > 2 && len(b) < 64 && b[0] == wire.JSON && json.Unmarshal(b[1:], &v) == nil && v.T == "sas"
}

// memo 对方说过的设置，每种只记最后一次
type memo struct {
	keys []string
	last map[string][]byte
}

func (m *memo) note(b []byte) {
	if len(b) < 2 || b[0] != wire.JSON || len(b) > 4096 {
		return
	}
	var v struct{ T string }
	if json.Unmarshal(b[1:], &v) != nil {
		return
	}
	switch v.T {
	case "hello", "set", "display", "vis", "sound", "stat":
		if m.last == nil {
			m.last = map[string][]byte{}
		}
		if m.last[v.T] == nil {
			m.keys = append(m.keys, v.T)
		}
		m.last[v.T] = b
	}
}

func (m *memo) all() (r [][]byte) {
	for _, k := range m.keys {
		r = append(r, m.last[k])
	}
	return
}
