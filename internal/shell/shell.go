// Package shell 远程终端：用当前登录用户的身份开一个命令行
package shell

import (
	"context"
	"encoding/json"
	"io"
	"time"

	"github.com/lyibai/hophome/internal/wire"
)

type Conn interface {
	Send([]byte) error
	Recv(context.Context) ([]byte, error)
}

type tty interface {
	io.ReadWriteCloser
	Resize(cols, rows int)
}

type size struct {
	T    string `json:"t"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

func (s size) ok() bool { return s.T == "resize" && s.Cols > 0 && s.Rows > 0 }

// Run 跑一次终端，命令行退出或通道断开时返回
func Run(ctx context.Context, c Conn) {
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
	t, err := open(min(max(z.Cols, 10), 500), min(max(z.Rows, 4), 300))
	if err != nil {
		c.Send(append([]byte{wire.Term}, err.Error()...))
		return
	}
	defer t.Close()
	go func() {
		defer stop()
		b := make([]byte, 32<<10)
		for {
			n, err := t.Read(b)
			if n > 0 && c.Send(append([]byte{wire.Term}, b[:n]...)) != nil {
				return
			}
			if err != nil {
				m, _ := json.Marshal(map[string]string{"t": "exit"})
				c.Send(append([]byte{wire.JSON}, m...))
				time.Sleep(200 * time.Millisecond)
				return
			}
		}
	}()
	for {
		b, err := c.Recv(ctx)
		if err != nil {
			return
		}
		if len(b) < 2 {
			continue
		}
		switch b[0] {
		case wire.Term:
			t.Write(b[1:])
		case wire.JSON:
			var m size
			if json.Unmarshal(b[1:], &m) == nil && m.ok() {
				t.Resize(min(max(m.Cols, 10), 500), min(max(m.Rows, 4), 300))
			}
		}
	}
}
