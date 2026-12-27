package ipcert

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"os"
	"testing"
	"time"
)

// 要先运行 pebble（Let's Encrypt 的测试服务器），再设置 PEBBLE_CA 为它的根证书，PEBBLE_HTTP 为它验证用的端口
func TestAgainstPebble(t *testing.T) {
	ca := os.Getenv("PEBBLE_CA")
	if ca == "" {
		t.Skip("没有设置 PEBBLE_CA")
	}
	b, err := os.ReadFile(ca)
	if err != nil {
		t.Fatal(err)
	}
	p := x509.NewCertPool()
	p.AppendCertsFromPEM(b)
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: p}}}
	m := &Manager{IP: net.ParseIP("127.0.0.1"), Dir: t.TempDir(), Directory: "https://localhost:14000/dir", Client: c}
	l, err := net.Listen("tcp", ":"+os.Getenv("PEBBLE_HTTP"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go http.Serve(l, m.Handler())
	for range 2 { // 第二次是续：账号已经有了
		if err := m.Renew(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if d := m.due(); d <= 0 || d > 5*24*time.Hour {
		t.Fatal("续期时间不对：", d)
	}
	s, err := tls.Listen("tcp", "127.0.0.1:0", m.TLS())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	go http.Serve(s, http.NotFoundHandler())
	x, err := tls.Dial("tcp", s.Addr().String(), &tls.Config{InsecureSkipVerify: true}) // 测试服务器的签发根每次都不同，这里只看证书内容
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	if err := x.ConnectionState().PeerCertificates[0].VerifyHostname("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	n := &Manager{IP: m.IP, Dir: m.Dir}
	if c, err := tls.LoadX509KeyPair(n.file("ip.crt"), n.file("ip.key")); err != nil || c.Leaf == nil {
		t.Fatal("存下来的证书读不回来：", err)
	}
}
