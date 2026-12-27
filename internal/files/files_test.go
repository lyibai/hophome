package files

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/lyibai/hophome/internal/wire"
)

// script 按顺序把写好的消息交出去，收下全部回复
type script struct {
	in   [][]byte
	out  [][]byte
	hold time.Duration // 交完以后等到 done 或 fail，最多这么久
	end  chan struct{}
	once sync.Once
	mu   sync.Mutex
}

func (s *script) done() chan struct{} {
	s.once.Do(func() { s.end = make(chan struct{}, 9) })
	return s.end
}

func (s *script) Send(b []byte) error {
	s.mu.Lock()
	s.out = append(s.out, b)
	s.mu.Unlock()
	if b[0] == wire.JSON && (bytes.Contains(b, []byte(`"done"`)) || bytes.Contains(b, []byte(`"fail"`))) {
		s.done() <- struct{}{}
	}
	return nil
}
func (s *script) Recv(context.Context) ([]byte, error) {
	if len(s.in) == 0 {
		if s.hold > 0 {
			select {
			case <-s.done():
			case <-time.After(s.hold):
			}
		}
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

// find 回复里第一条这种消息
func (s *script) find(t string) (m map[string]any) {
	for _, b := range s.out {
		var x map[string]any
		if b[0] == wire.JSON && json.Unmarshal(b[1:], &x) == nil && x["t"] == t {
			return x
		}
	}
	return nil
}

func (s *script) data() (r []byte) {
	for _, b := range s.out {
		if b[0] == wire.File {
			r = append(r, b[head:]...)
		}
	}
	return
}

func TestResume(t *testing.T) { // 断线以后，上传和下载都从断的地方接着来
	d := t.TempDir()
	p, key := filepath.Join(d, "大文件"), "0123456789abcdef0123456789abcdef"
	put := msg(map[string]any{"t": "put", "id": 1, "path": p, "size": 6, "key": key})
	Run(t.Context(), &script{in: [][]byte{put, chunk(1, 0, []byte("abcd"))}})
	if _, err := os.Stat(p); err == nil {
		t.Fatal("没传完就出现了")
	}
	s := &script{in: [][]byte{put, chunk(1, 4, []byte("ef"))}}
	Run(t.Context(), s)
	if b, _ := os.ReadFile(p); string(b) != "abcdef" || s.find("go")["at"] != 4.0 {
		t.Fatalf("%q %v", b, s.find("go"))
	}
	if es, _ := os.ReadDir(d); len(es) != 1 {
		t.Fatal("留下了没传完的文件")
	}
	s = &script{in: [][]byte{msg(map[string]any{"t": "put", "id": 1, "path": p + "2", "size": 6, "key": "../../0123456789abcdef0123456789ab"})}}
	if Run(t.Context(), s); s.find("fail") == nil {
		t.Fatal("编号没有检查")
	}
	old := filepath.Join(d, "."+key+partExt) // 一直没人来接着传的，过一天清掉
	os.WriteFile(old, []byte("x"), 0o600)
	os.Chtimes(old, time.Now(), time.Now().Add(-25*time.Hour))
	Run(t.Context(), &script{in: [][]byte{msg(map[string]any{"t": "list", "id": 1, "path": d})}})
	if _, err := os.Stat(old); err == nil {
		t.Fatal("旧的半截文件没有清掉")
	}

	st, _ := os.Stat(p)
	get := func(at, mod int64) *script {
		s := &script{in: [][]byte{msg(map[string]any{"t": "get", "id": 1, "path": p, "at": at, "mod": mod})}, hold: time.Second}
		Run(t.Context(), s)
		return s
	}
	if s := get(4, st.ModTime().UnixMilli()); string(s.data()) != "ef" || s.find("done")["size"] != 6.0 {
		t.Fatalf("%q", s.data())
	}
	if s := get(4, 1); s.find("fail") == nil {
		t.Fatal("文件变了还接着传")
	}
}

func TestFolder(t *testing.T) {
	d := filepath.Join(t.TempDir(), "照片")
	Run(t.Context(), &script{in: [][]byte{msg(map[string]any{"t": "mkdir", "id": 1, "path": filepath.Join(d, "空的"), "all": true}), msg(map[string]any{"t": "mkdir", "id": 2, "path": d, "all": true})}})
	os.WriteFile(filepath.Join(d, "一.txt"), []byte("内容"), 0o600)
	if runtime.GOOS != "windows" {
		os.Symlink("/etc", filepath.Join(d, "别处"))
	}
	s := &script{in: [][]byte{msg(map[string]any{"t": "get", "id": 1, "path": d})}, hold: 2 * time.Second}
	Run(t.Context(), s)
	b := s.data()
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err, s.find("fail"))
	}
	n := []string{}
	for _, f := range z.File {
		n = append(n, f.Name)
	}
	slices.Sort(n)
	if !slices.Equal(n, []string{"照片/", "照片/一.txt", "照片/空的/"}) {
		t.Fatal(n)
	}
	f, _ := z.Open("照片/一.txt")
	if c, _ := io.ReadAll(f); string(c) != "内容" || s.find("done")["size"] != float64(len(b)) {
		t.Fatalf("%q", c)
	}
}
