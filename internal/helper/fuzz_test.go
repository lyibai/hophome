package helper

import (
	"bytes"
	"testing"
)

func FuzzGet(f *testing.F) {
	f.Add([]byte{1, 0, 0, 0, 1, 9})
	f.Add([]byte{1, 255, 255, 255, 255})
	f.Fuzz(func(t *testing.T, b []byte) {
		if _, p, err := get(bytes.NewReader(b)); err == nil && len(p) != len(b[5:5+len(p)]) {
			t.Fatal("长度不对")
		}
		var m memo
		m.note(b)
	})
}
