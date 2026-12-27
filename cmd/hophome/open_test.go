package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestOpenUI(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if err := openUI(t.Context(), port, false); err == nil {
		t.Fatal("端口被占用时应当报错")
	}
	l.Close()
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- openUI(ctx, port, false) }()
	get := func(host string) (int, string) {
		q, _ := http.NewRequest("GET", "http://"+l.Addr().String()+"/", nil)
		q.Host = host
		for range 50 {
			r, err := http.DefaultTransport.RoundTrip(q)
			if err != nil {
				time.Sleep(20 * time.Millisecond)
				continue
			}
			defer r.Body.Close()
			b, _ := io.ReadAll(r.Body)
			return r.StatusCode, string(b)
		}
		t.Fatal("没有打开")
		return 0, ""
	}
	at := strings.Replace(l.Addr().String(), "127.0.0.1", "localhost", 1)
	if c, b := get(at); c != 200 || !strings.Contains(b, "app.js") {
		t.Fatal(c)
	}
	if c, _ := get(l.Addr().String()); c != 302 {
		t.Fatal("应当统一到 localhost", c)
	}
	if c, _ := get("evil.example"); c != http.StatusMisdirectedRequest {
		t.Fatal("别的域名也能打开", c)
	}
	if err := openUI(t.Context(), port, false); err != nil {
		t.Fatal("已经开着时应当直接用它", err)
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
