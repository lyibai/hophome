package shell

import (
	"context"
	"encoding/json"
	"io"
	"sync"

	"github.com/lyibai/hophome/internal/wire"
)

// Far 命令行开在另一个进程里（Windows 系统服务用）。run 把一次终端会话交给那个进程，直到它结束
func Far(run func(context.Context, Conn)) func(cols, rows int) (TTY, error) {
	return func(cols, rows int) (TTY, error) {
		f := &far{in: make(chan []byte, 64)}
		f.ctx, f.stop = context.WithCancel(context.Background())
		f.r, f.w = io.Pipe()
		f.Resize(cols, rows)
		go func() { run(f.ctx, f); f.Close() }()
		return f, nil
	}
}

type far struct {
	ctx  context.Context
	stop context.CancelFunc
	in   chan []byte
	r    *io.PipeReader
	w    *io.PipeWriter
	once sync.Once
}

// 这两个给另一个进程用
func (f *far) Send(b []byte) (err error) {
	if len(b) > 1 && b[0] == wire.Term {
		_, err = f.w.Write(b[1:])
	}
	return
}

func (f *far) Recv(ctx context.Context) ([]byte, error) {
	select {
	case b := <-f.in:
		return b, nil
	case <-f.ctx.Done():
		return nil, io.EOF
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (f *far) put(b []byte) error {
	select {
	case f.in <- b:
		return nil
	case <-f.ctx.Done():
		return io.ErrClosedPipe
	}
}

func (f *far) Read(b []byte) (int, error) { return f.r.Read(b) }

func (f *far) Write(b []byte) (int, error) {
	return len(b), f.put(append([]byte{wire.Term}, b...))
}

func (f *far) Resize(cols, rows int) {
	b, _ := json.Marshal(size{T: "resize", Cols: cols, Rows: rows})
	f.put(append([]byte{wire.JSON}, b...))
}

func (f *far) Close() error {
	f.once.Do(func() { f.stop(); f.w.Close(); f.r.Close() })
	return nil
}
