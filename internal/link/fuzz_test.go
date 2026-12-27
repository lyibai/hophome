package link

import (
	"testing"

	"github.com/lyibai/hophome/internal/e2e"
)

type sink struct{}

func (sink) Write([]byte) error { return nil }
func (sink) Close()             {}

// 已配对的设备也可能被人控制：密钥对、内容乱来时，最多断开这一个会话，不能让程序退出
func FuzzPeer(f *testing.F) {
	f.Add([]byte{opAck, 0, 0, 0, 0, 0, 0, 0, 9}, []byte{fin, 1})
	f.Add([]byte{opUse, 0}, []byte{fin | inner, '{'})
	f.Add([]byte{opPong, 0, 0, 0, 0, 0, 0, 0, 0, 0}, []byte{0})
	k, _ := e2e.NewKey()
	h, _ := e2e.NewKey()
	f.Fuzz(func(t *testing.T, ctl, data []byte) {
		i, m, _ := e2e.Start(e2e.Connect, k, h.Public, nil, nil)
		q, err := e2e.Accept(h, m, nil)
		if err != nil {
			t.Fatal(err)
		}
		hc, r, _ := q.Reply(nil)
		c, _, _ := i.Finish(r)
		s := New(t.Context(), hc, false)
		defer s.Close(nil)
		recv, _ := s.Add(0, "relay", sink{})
		for range 2 {
			_, b, _ := c.Seal(e2e.Ctl, ctl)
			recv(b)
			_, b, _ = c.Seal(e2e.Data, data)
			recv(b)
		}
		s.mu.Lock()
		if s.base > s.next || s.size < 0 {
			t.Fatalf("确认超过了发出的：%d > %d，积压 %d", s.base, s.next, s.size)
		}
		s.mu.Unlock()
	})
}
