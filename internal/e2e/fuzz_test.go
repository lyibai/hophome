package e2e

import "testing"

// 谁都能敲门，第一条消息是最先碰到的外来内容
func FuzzAccept(f *testing.F) {
	me, _ := NewKey()
	other, _ := NewKey()
	psk := make([]byte, 32)
	for _, m := range []byte{Connect, Pair} {
		_, b, err := Start(m, other, me.Public, psk, []byte("x"))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Add([]byte{Hello})
	f.Fuzz(func(t *testing.T, b []byte) {
		if q, err := Accept(me, b, psk); err == nil {
			if _, _, err := q.Reply(nil); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// 没有密钥，编不出能解开的内容
func FuzzOpen(f *testing.F) {
	a, _ := NewKey()
	b, _ := NewKey()
	i, m, _ := Start(Connect, a, b.Public, nil, nil)
	q, err := Accept(b, m, nil)
	if err != nil {
		f.Fatal(err)
	}
	_, r, _ := q.Reply(nil)
	c, _, err := i.Finish(r)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(make([]byte, head+16))
	f.Add([]byte{Ctl})
	f.Fuzz(func(t *testing.T, b []byte) {
		if _, _, _, err := c.Open(b); err == nil {
			t.Fatal("解开了伪造的内容")
		}
	})
}
