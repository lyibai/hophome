//go:build cgo

package platform

import "testing"

func FuzzEvent(f *testing.F) {
	f.Add([]byte{3, 0, 0, 0, 'a', 'b', 0, 0})
	f.Add([]byte{255, 255, 255, 255, 1})
	f.Fuzz(func(t *testing.T, b []byte) {
		e := &wlEvent{b: b, c: &wlConn{}}
		for range 4 {
			e.s()
			e.i()
			e.fd()
		}
	})
}
