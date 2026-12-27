//go:build !windows

package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lyibai/hophome/internal/wire"
)

type line struct {
	in  chan []byte
	mu  sync.Mutex
	out bytes.Buffer
	msg string
}

func (l *line) Send(b []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if b[0] == wire.Term {
		l.out.Write(b[1:])
	} else {
		l.msg += string(b[1:])
	}
	return nil
}

func (l *line) Recv(ctx context.Context) ([]byte, error) {
	select {
	case b, ok := <-l.in:
		if !ok {
			return nil, errors.New("断了")
		}
		return b, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (l *line) has(t *testing.T, s string) {
	t.Helper()
	for range 400 {
		l.mu.Lock()
		ok := strings.Contains(l.out.String()+l.msg, s)
		l.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("没有等到 %q：%q %q", s, l.out.String(), l.msg)
}

var keep Keeper

func attach(key string, at int) (*line, chan struct{}) { return keep.attach("甲", key, at) }

func (k *Keeper) attach(dev, key string, at int) (*line, chan struct{}) {
	l, done := &line{in: make(chan []byte, 9)}, make(chan struct{})
	b, _ := json.Marshal(size{T: "resize", Cols: 90, Rows: 30, Key: key, At: int64(at)})
	l.in <- append([]byte{wire.JSON}, b...)
	go func() { k.Run(context.Background(), l, dev); close(done) }()
	return l, done
}

func (l *line) typ(s string) { l.in <- append([]byte{wire.Term}, s...) }

func TestComeBack(t *testing.T) { // 断线时命令接着跑，回来以后不重复、不缺
	t.Setenv("SHELL", "/bin/sh")
	key := strings.Repeat("ab", 16)
	a, done := attach(key, 0)
	a.has(t, `"new"`)
	a.typ("x=$((40+2)); echo first$x; sleep 1; echo second$x\n")
	a.has(t, "first42")
	close(a.in)
	<-done
	got := a.out.Len()
	time.Sleep(1200 * time.Millisecond)
	b, done := attach(key, got)
	b.has(t, `"back"`)
	b.has(t, "second42")
	if strings.Contains(b.out.String(), "first42") {
		t.Fatalf("重复了：%q", b.out.String())
	}
	b.typ("echo third$x\n")
	b.has(t, "third42")
	c, last := attach(key, 0) // 同一个编号再接一次，前一个让位
	<-done
	c.has(t, "third42")
	c.in <- append([]byte{wire.JSON}, `{"t":"bye"}`...)
	<-last
	if len(keep.held) != 0 {
		t.Fatal("自己关掉的还留着")
	}
}

func TestForget(t *testing.T) { // 一直不回来就结束；没有编号的断线就结束；很多输出也不会卡住
	t.Setenv("SHELL", "/bin/sh")
	defer func(d time.Duration) { wait = d }(wait)
	wait = 300 * time.Millisecond
	key := strings.Repeat("cd", 16)
	a, done := attach(key, 0)
	a.has(t, `"new"`)
	a.typ("i=0; while [ $i -lt 40000 ]; do echo 1234567890123456789012345678901234567890123456789012345678901234567890; i=$((i+1)); done; echo e''nd\n")
	a.has(t, "end")
	close(a.in)
	<-done
	time.Sleep(600 * time.Millisecond)
	keep.mu.Lock()
	n := len(keep.held)
	keep.mu.Unlock()
	if n != 0 {
		t.Fatal("过了时间还留着")
	}
	b, done := attach("", 0)
	b.typ("exit\n")
	b.has(t, `"exit"`)
	<-done
}

func TestOnlySameDevice(t *testing.T) { // 别的设备拿着编号也接不上；移除设备后留着的马上结束；开在别的进程里也一样
	t.Setenv("SHELL", "/bin/sh")
	key := strings.Repeat("ef", 16)
	k := &Keeper{Open: Far(func(c context.Context, n Conn) { (&Keeper{}).Run(c, n, "") })}
	a, done := k.attach("甲", key, 0)
	a.typ("x=$((40+2)); echo a$x; stty size\n")
	a.has(t, "a42")
	a.has(t, "30 90")
	b, end := k.attach("乙", key, 0)
	b.has(t, `"new"`)
	b.typ("echo b${x}b\n")
	b.has(t, "bb")
	close(a.in)
	<-done
	k.Sweep(func(d string) bool { return d == "乙" })
	if len(k.held) != 1 {
		t.Fatal(len(k.held))
	}
	a, done = k.attach("甲", key, 0)
	a.has(t, `"new"`)
	a.typ("exit\n")
	a.has(t, `"exit"`)
	<-done
	close(b.in)
	<-end
	k.Sweep(func(string) bool { return false })
}
