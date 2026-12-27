package link

import (
	"testing"
	"time"
)

func TestDirectWithDeadSTUN(t *testing.T) { // STUN 不回应时，同一个网里照样要能直连
	t.Parallel()
	n, ok := &Net{}, make(chan struct{}, 2)
	dead := []string{"stun:127.0.0.1:9"}
	o, fin, err := n.offer(t.Context(), dead, func(p *dcPipe) { ok <- struct{}{} })
	if err != nil {
		t.Fatal(err)
	}
	a, pc, err := n.answer(t.Context(), o, dead, func(p *dcPipe) { ok <- struct{}{} })
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	if err := fin(a); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case <-ok:
		case <-time.After(15 * time.Second):
			t.Fatal("没有连上")
		}
	}
}
