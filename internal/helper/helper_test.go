package helper

import (
	"context"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lyibai/hophome/internal/wire"
)

type fake struct {
	in  chan []byte
	out chan []byte
}

func (f *fake) Send(b []byte) error { f.out <- append([]byte(nil), b...); return nil }
func (f *fake) Recv(c context.Context) ([]byte, error) {
	select {
	case b := <-f.in:
		return b, nil
	case <-c.Done():
		return nil, c.Err()
	}
}
func (f *fake) RTT() time.Duration { return 42 * time.Millisecond }

func proc(run func(io.Reader, io.Writer)) *Proc {
	ir, iw := io.Pipe()
	or, ow := io.Pipe()
	go func() { run(ir, ow); ow.Close(); ir.Close() }()
	return &Proc{In: iw, Out: or, Kill: func() {}}
}

func TestFilesThroughHelper(t *testing.T) {
	f := &fake{make(chan []byte), make(chan []byte, 16)}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, f, Job{What: "files"}, func() (*Proc, error) {
			return proc(func(r io.Reader, w io.Writer) { Serve(t.Context(), r, w) }), nil
		}, func() bool { return false })
	}()
	f.in <- append([]byte{wire.JSON}, `{"t":"ls","id":1,"path":"`+strings.ReplaceAll(t.TempDir(), `\`, `\\`)+`"}`...)
	select {
	case b := <-f.out:
		if len(b) == 0 || b[0] != wire.JSON {
			t.Fatal(string(b))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("没有回答")
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestDesktopComesBack(t *testing.T) { // 换了人登录，新的帮手要知道对方说过的设置
	f := &fake{make(chan []byte), make(chan []byte, 64)}
	var n atomic.Int32
	var old atomic.Bool
	go Run(t.Context(), f, Job{What: "desktop"}, func() (*Proc, error) {
		i := n.Add(1)
		return proc(func(r io.Reader, w io.Writer) {
			get(r)
			for {
				k, b, err := get(r)
				if err != nil {
					return
				}
				if k == kData {
					w.Write([]byte{0, 0, 0, 0, byte(len(b) + 1), byte('0' + i)})
					w.Write(b)
				}
			}
		}), nil
	}, func() bool { return n.Load() == 1 && old.Load() })
	want := func(s string) {
		t.Helper()
		select {
		case b := <-f.out:
			if string(b) != s {
				t.Fatalf("%q，应当是 %q", b, s)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("等不到 " + s)
		}
	}
	a, b, c := "\x02"+`{"t":"hello"}`, "\x02"+`{"t":"key"}`, "\x02"+`{"t":"set","tier":"max"}`
	if wire.JSON != 2 {
		t.Fatal("格式变了")
	}
	for _, x := range []string{a, b, c} {
		f.in <- []byte(x)
		want("1" + x)
	}
	old.Store(true)
	want("2" + a) // 按键不重来，设置重来
	want("2" + c)
}
