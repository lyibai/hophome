package files

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/lyibai/hophome/internal/wire"
)

// script 按顺序把写好的消息交出去，收下全部回复
type script struct {
	in  [][]byte
	out [][]byte
}

func (s *script) Send(b []byte) error { s.out = append(s.out, b); return nil }
func (s *script) Recv(context.Context) ([]byte, error) {
	if len(s.in) == 0 {
		return nil, errors.New("完")
	}
	b := s.in[0]
	s.in = s.in[1:]
	return b, nil
}

func msg(v any) []byte { b, _ := json.Marshal(v); return append([]byte{wire.JSON}, b...) }

func chunk(id uint32, off uint64, b []byte) []byte {
	h := binary.BigEndian.AppendUint32([]byte{wire.File}, id)
	return append(binary.BigEndian.AppendUint64(h, off), b...)
}

func TestKeepMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不用这种权限")
	}
	p := filepath.Join(t.TempDir(), "私密.txt")
	if err := os.WriteFile(p, []byte("旧"), 0o600); err != nil {
		t.Fatal(err)
	}
	Run(t.Context(), &script{in: [][]byte{msg(map[string]any{"t": "put", "id": 1, "path": p, "size": 3, "over": true}), chunk(1, 0, []byte("new"))}})
	b, _ := os.ReadFile(p)
	st, err := os.Stat(p)
	if err != nil || string(b) != "new" || st.Mode().Perm() != 0o600 {
		t.Fatalf("覆盖后内容 %q，权限 %v，%v", b, st.Mode(), err)
	}
}

// 内容、位置、编号乱来时，已有的文件不能变，也不留下半截文件
func FuzzChunk(f *testing.F) {
	f.Add(uint32(1), uint64(0), []byte("abc"))
	f.Add(uint32(1), uint64(1)<<63, []byte("abc"))
	f.Add(uint32(2), uint64(2), []byte(""))
	f.Fuzz(func(t *testing.T, id uint32, off uint64, b []byte) {
		d := t.TempDir()
		p := filepath.Join(d, "a")
		os.WriteFile(p, []byte("old"), 0o600)
		Run(t.Context(), &script{in: [][]byte{msg(map[string]any{"t": "put", "id": 1, "path": p, "size": 3, "over": true}), chunk(id, off, b), append([]byte{wire.JSON}, '{')}})
		got, _ := os.ReadFile(p)
		want := "old"
		if id == 1 && off == 0 && len(b) == 3 {
			want = string(b)
		}
		es, _ := os.ReadDir(d)
		if string(got) != want || len(es) != 1 {
			t.Fatalf("内容 %q，应为 %q；文件夹里有 %d 个文件", got, want, len(es))
		}
	})
}
