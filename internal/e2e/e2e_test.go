package e2e

import (
	"bytes"
	"crypto/rand"
	"testing"
)

func keys(t *testing.T) (a, b Key) {
	t.Helper()
	a, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	b, _ = NewKey()
	return
}

func secret() []byte { b := make([]byte, 32); rand.Read(b); return b }

func shake(t *testing.T, mode byte, me, host Key, psk, hostPSK []byte) (*Crypt, *Crypt, error) {
	t.Helper()
	i, m, err := Start(mode, me, host.Public, psk, []byte("name"))
	if err != nil {
		t.Fatal(err)
	}
	q, err := Accept(host, m, hostPSK)
	if err != nil {
		return nil, nil, err
	}
	if !bytes.Equal(q.Peer, me.Public) || string(q.Payload) != "name" {
		t.Fatal("对方的身份或内容不对")
	}
	hc, r, err := q.Reply([]byte("host"))
	if err != nil {
		t.Fatal(err)
	}
	c, p, err := i.Finish(r)
	if err == nil && string(p) != "host" {
		t.Fatal("回复不对")
	}
	return c, hc, err
}

func TestHandshake(t *testing.T) {
	a, b := keys(t)
	s := secret()
	for _, mode := range []byte{Connect, Pair} {
		c, h, err := shake(t, mode, a, b, s, s)
		if err != nil {
			t.Fatal(err)
		}
		for _, kind := range []byte{Data, Ctl} {
			for _, d := range [][2]*Crypt{{c, h}, {h, c}} {
				_, f, _ := d[0].Seal(kind, []byte("你好"))
				if bytes.Contains(f, []byte("你好")) {
					t.Fatal("没有加密")
				}
				k, _, p, err := d[1].Open(f)
				if err != nil || k != kind || string(p) != "你好" {
					t.Fatal(k, p, err)
				}
				if _, _, _, err = d[0].Open(f); err == nil {
					t.Fatal("自己发出的内容不能原样弹回来")
				}
			}
		}
	}
}

func TestPairNeedsSecret(t *testing.T) {
	a, b := keys(t)
	if _, _, err := shake(t, Pair, a, b, secret(), secret()); err == nil {
		t.Fatal("口令不对也配对成功了")
	}
	if _, _, err := shake(t, Pair, a, b, secret(), nil); err == nil {
		t.Fatal("没有等待配对时不该应答")
	}
}

func TestWrongHost(t *testing.T) { // 中继换成自己的电脑来冒充
	a, b := keys(t)
	evil, _ := NewKey()
	_, m, _ := Start(Connect, a, b.Public, nil, nil)
	if _, err := Accept(evil, m, nil); err == nil {
		t.Fatal("别的电脑能解开给这台电脑的握手")
	}
}

func TestEveryByteCounts(t *testing.T) {
	a, b := keys(t)
	i, m, _ := Start(Connect, a, b.Public, nil, []byte("x"))
	for n := range m {
		x := bytes.Clone(m)
		x[n] ^= 1
		if q, err := Accept(b, x, nil); err == nil {
			if _, r, _ := q.Reply(nil); r != nil {
				if _, _, err := i.Finish(r); err == nil {
					t.Fatalf("握手第 %d 字节改了没发现", n)
				}
			}
		}
	}
	c, h, err := shake(t, Connect, a, b, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, f, _ := c.Seal(Data, []byte("abc"))
	for n := range f {
		x := bytes.Clone(f)
		x[n] ^= 1
		if _, _, _, err := h.Open(x); err == nil {
			t.Fatalf("数据第 %d 字节改了没发现", n)
		}
	}
	if _, _, _, err := h.Open(f[:len(f)-1]); err == nil {
		t.Fatal("截短了没发现")
	}
}
