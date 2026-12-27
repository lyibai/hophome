package power

import (
	"bytes"
	"net"
	"testing"
	"time"
)

func TestWake(t *testing.T) {
	l, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	to := []net.IP{net.IPv4(127, 0, 0, 1)}
	if n := wake([]string{"乱写的", "00:00:5e:00:53:01:02:03", "00:00:5e:00:53:01"}, to, l.LocalAddr().(*net.UDPAddr).Port); n != 1 {
		t.Fatalf("发了 %d 个，应为 1 个", n)
	}
	b := make([]byte, 200)
	l.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err := l.Read(b)
	if err != nil || n != 102 || !bytes.Equal(b[:6], bytes.Repeat([]byte{255}, 6)) || !bytes.Equal(b[96:102], []byte{0, 0, 0x5e, 0, 0x53, 1}) {
		t.Fatalf("内容不对：%d %x %v", n, b[:n], err)
	}
}

func TestAwake(t *testing.T) { // 能反复开关，不会卡住
	for range 3 {
		Awake(true)()
		Awake(false)()
	}
}
