// Package shell 远程终端：用当前登录用户的身份开一个命令行
package shell

import (
	"context"
	"encoding/json"
	"io"
	"regexp"
	"sync"
	"time"

	"github.com/lyibai/hophome/internal/wire"
)

type Conn interface {
	Send([]byte) error
	Recv(context.Context) ([]byte, error)
}

// TTY 一个命令行的输入和输出
type TTY interface {
	io.ReadWriteCloser
	Resize(cols, rows int)
}

type size struct {
	T    string `json:"t"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
	Key  string `json:"key"` // 对方自己编的编号；断线后凭它接回同一个命令行
	At   int64  `json:"at"`  // 对方已经收到这么多输出
}

func (s size) ok() bool { return s.T == "resize" && s.Cols > 0 && s.Rows > 0 }

const (
	most  = 1 << 20   // 留着最近这么多输出，接回来时补上
	ahead = 512 << 10 // 有人看着时，输出最多比对方快这么多
)

var (
	wait  = 10 * time.Minute // 断线后等这么久，没回来就结束
	keyOK = regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString
)

// Keeper 看管命令行：断线以后留着，等同一台设备接回来
type Keeper struct {
	Open func(cols, rows int) (TTY, error) // 空的就在这个进程里开
	mu   sync.Mutex
	held map[string]*job
}

// Sweep 结束那些已经没有权限的设备留下的命令行
func (k *Keeper) Sweep(ok func(dev string) bool) {
	k.mu.Lock()
	bad := []*job{}
	for _, j := range k.held {
		if !ok(j.dev) {
			bad = append(bad, j)
		}
	}
	k.mu.Unlock()
	for _, j := range bad {
		j.kill()
	}
}

// job 一个正在运行的命令行。断线以后它还在，等人接回来
type job struct {
	t    TTY
	k    *Keeper
	dev  string // 哪台设备开的
	key  string
	mu   sync.Mutex
	cond *sync.Cond
	buf  []byte // 最近的输出，最后一个字节是第 end 个
	end  int64
	pos  int64 // 看着的人收到哪里
	who  int   // 第几次接上；0 是没有人看着
	n    int
	over bool // 命令行自己结束了
	cols int
	rows int
	bye  *time.Timer
}

func (j *job) read() {
	b := make([]byte, 32<<10)
	for {
		n, err := j.t.Read(b)
		j.mu.Lock()
		j.buf = append(j.buf, b[:n]...)
		j.end += int64(n)
		if x := len(j.buf) - most; x > most/4 { // 攒多了再挪，省得每次都搬
			j.buf = append([]byte(nil), j.buf[x:]...)
		}
		j.over = err != nil
		j.cond.Broadcast()
		for j.who != 0 && j.end-j.pos > ahead && !j.over {
			j.cond.Wait()
		}
		j.mu.Unlock()
		if err != nil {
			return
		}
	}
}

// resize 大小没变就不动它：Windows 会把整个屏幕重画一遍
func (j *job) resize(cols, rows int) {
	cols, rows = min(max(cols, 10), 500), min(max(rows, 4), 300)
	j.mu.Lock()
	same := cols == j.cols && rows == j.rows
	j.cols, j.rows = cols, rows
	j.mu.Unlock()
	if !same {
		j.t.Resize(cols, rows)
	}
}

func (j *job) kill() {
	j.k.mu.Lock()
	if j.k.held[j.key] == j {
		delete(j.k.held, j.key)
	}
	j.k.mu.Unlock()
	j.t.Close()
}

// take 接上，返回这是第几次；原来看着的人让位
func (j *job) take(at int64) int {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.bye != nil {
		j.bye.Stop()
	}
	j.n++
	j.who, j.pos = j.n, max(j.end-int64(len(j.buf)), min(at, j.end))
	j.cond.Broadcast()
	return j.who
}

// leave 断线了。留着的话，等一阵再结束
func (j *job) leave(who int, keep bool) {
	j.mu.Lock()
	mine := j.who == who
	if mine {
		j.who = 0
		if keep {
			j.bye = time.AfterFunc(wait, j.kill)
		}
		j.cond.Broadcast()
	}
	j.mu.Unlock()
	if mine && !keep {
		j.kill()
	}
}

// send 把输出送给对方，直到断线、让位或命令行结束。结束时返回 true
func (j *job) send(c Conn, who int) bool {
	for {
		j.mu.Lock()
		for j.who == who && j.pos == j.end && !j.over {
			j.cond.Wait()
		}
		if j.who != who {
			j.mu.Unlock()
			return false
		}
		b := j.buf[int64(len(j.buf))-(j.end-j.pos):]
		b = append([]byte{wire.Term}, b[:min(len(b), 32<<10)]...)
		over := len(b) == 1
		j.mu.Unlock()
		if over {
			return true
		}
		if c.Send(b) != nil {
			return false
		}
		j.mu.Lock()
		if j.who == who {
			j.pos += int64(len(b) - 1)
			j.cond.Broadcast()
		}
		j.mu.Unlock()
	}
}

func tell(c Conn, t string) {
	m, _ := json.Marshal(map[string]string{"t": t})
	c.Send(append([]byte{wire.JSON}, m...))
}

// Run 给设备 dev 跑一次终端。命令行退出时结束；对方给了编号的，断线后命令行还会留一阵
func (k *Keeper) Run(ctx context.Context, c Conn, dev string) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	z := size{Cols: 100, Rows: 30}
	w, done := context.WithTimeout(ctx, 5*time.Second) // 第一条是窗口大小
	if b, err := c.Recv(w); err == nil && len(b) > 1 && b[0] == wire.JSON {
		var m size
		if json.Unmarshal(b[1:], &m) == nil && m.ok() {
			z = m
		}
	}
	done()
	if keyOK(z.Key) {
		z.Key = dev + "/" + z.Key // 只有同一台设备能接回来
	} else {
		z.Key = ""
	}
	cols, rows := min(max(z.Cols, 10), 500), min(max(z.Rows, 4), 300)
	k.mu.Lock()
	j := k.held[z.Key]
	k.mu.Unlock()
	if j != nil {
		j.resize(cols, rows)
		tell(c, "back")
	} else {
		op := k.Open
		if op == nil {
			op = open
		}
		t, err := op(cols, rows)
		if err != nil {
			c.Send(append([]byte{wire.Term}, err.Error()...))
			return
		}
		j = &job{t: t, k: k, dev: dev, key: z.Key, cols: cols, rows: rows}
		j.cond = sync.NewCond(&j.mu)
		if z.At = 0; z.Key != "" {
			k.mu.Lock()
			if k.held == nil {
				k.held = map[string]*job{}
			}
			if len(k.held) < 8 {
				k.held[z.Key] = j
			} else {
				z.Key = "" // 留着的太多了，这个断线就结束
			}
			k.mu.Unlock()
			tell(c, "new")
		}
		go j.read()
	}
	who, keep := j.take(z.At), z.Key != ""
	var end sync.WaitGroup
	defer end.Wait()
	defer func() { // 先让位，送输出的那边才停得下来
		stop()
		j.leave(who, keep)
	}()
	over := make(chan struct{})
	end.Add(1)
	go func() {
		defer end.Done()
		defer stop()
		if j.send(c, who) {
			close(over)
			tell(c, "exit")
			time.Sleep(200 * time.Millisecond)
		}
	}()
	for {
		b, err := c.Recv(ctx)
		if err != nil {
			select {
			case <-over:
				keep = false
			default:
			}
			return
		}
		if len(b) < 2 {
			continue
		}
		switch b[0] {
		case wire.Term:
			j.t.Write(b[1:])
		case wire.JSON:
			var m size
			if json.Unmarshal(b[1:], &m) != nil {
				continue
			}
			if m.T == "bye" { // 对方自己关掉的，不用留
				keep = false
				return
			}
			if m.ok() {
				j.resize(m.Cols, m.Rows)
			}
		}
	}
}
