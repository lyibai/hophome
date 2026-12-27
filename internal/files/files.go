// Package files 传文件：列目录、下载、上传、改名、删除。用当前登录用户的身份，能看到的和他自己打开时一样
package files

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/lyibai/hophome/internal/wire"
)

type Conn interface {
	Send([]byte) error
	Recv(context.Context) ([]byte, error)
}

const (
	head   = 13 // [5][id u32][offset u64]
	block  = 256 << 10
	report = 1 << 20 // 每写下这么多就告诉对方一次，对方据此控制快慢
	most   = 20000   // 一个目录最多列这么多
)

type req struct {
	T    string `json:"t"`
	ID   uint32 `json:"id"`
	Path string `json:"path"`
	To   string `json:"to"`
	Size int64  `json:"size"`
	Over bool   `json:"over"`
}

type item struct {
	Name string `json:"n"`
	Path string `json:"p,omitempty"` // 只有「常用位置」里才给，其他地方由目录加名字得到
	Dir  bool   `json:"d,omitempty"`
	Size int64  `json:"s"`
	Mod  int64  `json:"m"`
}

type upload struct {
	f         *os.File
	part, to  string
	size, got int64
	told      int64
	over      bool
}

type service struct {
	c    Conn
	ctx  context.Context
	mu   sync.Mutex
	gets map[uint32]context.CancelFunc
	ups  map[uint32]*upload // 只在 Run 里用
}

func (s *service) json(v any) error {
	b, _ := json.Marshal(v)
	return s.c.Send(append([]byte{wire.JSON}, b...))
}

func reason(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "找不到这个文件或文件夹"
	case errors.Is(err, fs.ErrPermission):
		return "没有权限"
	case errors.Is(err, fs.ErrExist):
		return "已经有同名的文件"
	}
	return err.Error()
}

func (s *service) fail(id uint32, err error) {
	s.json(map[string]any{"t": "fail", "id": id, "m": reason(err)})
}

// Run 处理文件请求，直到通道断开
func Run(ctx context.Context, c Conn) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	s := &service{c: c, ctx: ctx, gets: map[uint32]context.CancelFunc{}, ups: map[uint32]*upload{}}
	defer func() {
		for id := range s.ups {
			s.drop(id)
		}
	}()
	for {
		b, err := c.Recv(ctx)
		if err != nil {
			return
		}
		if len(b) > head && b[0] == wire.File {
			s.chunk(binary.BigEndian.Uint32(b[1:]), int64(binary.BigEndian.Uint64(b[5:])), b[head:])
			continue
		}
		var m req
		if len(b) < 2 || b[0] != wire.JSON || json.Unmarshal(b[1:], &m) != nil {
			continue
		}
		if err := s.handle(m); err != nil {
			s.fail(m.ID, err)
		}
	}
}

var errPath = errors.New("路径不对")

func (s *service) handle(m req) error {
	if m.T == "stop" {
		s.mu.Lock()
		if f := s.gets[m.ID]; f != nil {
			f()
		}
		s.mu.Unlock()
		s.drop(m.ID)
		return nil
	}
	if m.T == "list" && m.Path == "" {
		return s.json(map[string]any{"t": "list", "id": m.ID, "path": "", "sep": string(filepath.Separator), "items": places()})
	}
	if !filepath.IsAbs(m.Path) || strings.ContainsRune(m.Path, 0) {
		return errPath
	}
	p := filepath.Clean(m.Path)
	switch m.T {
	case "list":
		return s.list(m.ID, p)
	case "get":
		return s.get(m.ID, p)
	case "put":
		return s.put(m, p)
	case "mkdir":
		if err := os.Mkdir(p, 0o755); err != nil {
			return err
		}
	case "move":
		if !filepath.IsAbs(m.To) {
			return errPath
		}
		if _, err := os.Lstat(m.To); err == nil {
			return fs.ErrExist
		}
		if err := os.Rename(p, m.To); err != nil {
			return err
		}
	case "rm": // 只删文件和空文件夹，不会一下删掉一整个目录
		if err := os.Remove(p); err != nil {
			if es, e := os.ReadDir(p); e == nil && len(es) > 0 {
				return errors.New("文件夹里还有东西，请先清空")
			}
			return err
		}
	default:
		return errors.New("不支持")
	}
	return s.json(map[string]any{"t": "done", "id": m.ID})
}

func (s *service) list(id uint32, p string) error {
	es, err := os.ReadDir(p)
	if err != nil {
		return err
	}
	cut := len(es) > most
	r := make([]item, 0, min(len(es), most))
	for _, e := range es[:min(len(es), most)] {
		if strings.HasSuffix(e.Name(), partExt) {
			continue
		}
		st, err := os.Stat(filepath.Join(p, e.Name())) // 快捷方式按它指向的东西显示
		if err != nil {
			if st, err = e.Info(); err != nil {
				continue
			}
		}
		r = append(r, item{Name: e.Name(), Dir: st.IsDir(), Size: st.Size(), Mod: st.ModTime().UnixMilli()})
	}
	up := filepath.Dir(p)
	if up == p {
		up = ""
	}
	return s.json(map[string]any{"t": "list", "id": id, "path": p, "up": up, "sep": string(filepath.Separator), "items": r, "cut": cut})
}

func (s *service) get(id uint32, p string) error {
	st, err := os.Stat(p)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() { // 设备、管道会一直读不完
		return errors.New("这不是普通文件")
	}
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	ctx, stop := context.WithCancel(s.ctx)
	s.mu.Lock()
	if len(s.gets) >= 4 || s.gets[id] != nil {
		s.mu.Unlock()
		stop()
		f.Close()
		return errors.New("同时下载的文件太多")
	}
	s.gets[id] = stop
	s.mu.Unlock()
	s.json(map[string]any{"t": "get", "id": id, "size": st.Size(), "name": filepath.Base(p)})
	go func() {
		defer func() { stop(); f.Close(); s.mu.Lock(); delete(s.gets, id); s.mu.Unlock() }()
		var off int64
		for ctx.Err() == nil {
			b := make([]byte, head+block)
			n, err := io.ReadFull(f, b[head:])
			if n > 0 {
				b[0] = wire.File
				binary.BigEndian.PutUint32(b[1:], id)
				binary.BigEndian.PutUint64(b[5:], uint64(off))
				if s.c.Send(b[:head+n]) != nil {
					return
				}
				off += int64(n)
			}
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				s.json(map[string]any{"t": "done", "id": id, "size": off})
				return
			}
			if err != nil {
				s.fail(id, err)
				return
			}
		}
	}()
	return nil
}

const partExt = ".hophome-part"

func (s *service) put(m req, p string) error {
	if m.Size < 0 || s.ups[m.ID] != nil || len(s.ups) >= 4 {
		return errors.New("同时上传的文件太多")
	}
	if st, err := os.Stat(p); err == nil && (!m.Over || !st.Mode().IsRegular()) {
		return fs.ErrExist
	}
	f, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+".*"+partExt)
	if err != nil {
		return err
	}
	s.ups[m.ID] = &upload{f: f, part: f.Name(), to: p, size: m.Size, over: m.Over}
	s.json(map[string]any{"t": "go", "id": m.ID})
	if m.Size == 0 {
		return s.finish(m.ID)
	}
	return nil
}

func (s *service) chunk(id uint32, off int64, b []byte) {
	u := s.ups[id]
	if u == nil {
		return
	}
	err := errors.New("传输的内容对不上")
	if off == u.got && u.got+int64(len(b)) <= u.size {
		_, err = u.f.Write(b)
		u.got += int64(len(b))
	}
	if err == nil && u.got == u.size {
		err = s.finish(id)
	} else if err == nil && u.got-u.told >= report {
		u.told = u.got
		s.json(map[string]any{"t": "at", "id": id, "n": u.got})
	}
	if err != nil {
		s.drop(id)
		s.fail(id, err)
	}
}

func (s *service) finish(id uint32) error {
	u := s.ups[id]
	err := u.f.Close()
	if err == nil && !u.over {
		if _, e := os.Lstat(u.to); e == nil {
			err = fs.ErrExist
		}
	}
	if err == nil {
		mode := os.FileMode(0o644)
		if st, e := os.Stat(u.to); e == nil { // 覆盖时保留原来的权限，只给自己看的文件不能变成谁都能看
			mode = st.Mode().Perm()
		}
		os.Chmod(u.part, mode)
		err = os.Rename(u.part, u.to)
	}
	if err != nil {
		return err
	}
	delete(s.ups, id)
	return s.json(map[string]any{"t": "done", "id": id})
}

func (s *service) drop(id uint32) {
	if u := s.ups[id]; u != nil {
		u.f.Close()
		os.Remove(u.part)
		delete(s.ups, id)
	}
}

func places() []item {
	r := []item{}
	add := func(n, p string) {
		if st, err := os.Stat(p); err == nil && st.IsDir() && !slices.ContainsFunc(r, func(x item) bool { return x.Path == p }) {
			r = append(r, item{Name: n, Path: p, Dir: true, Mod: st.ModTime().UnixMilli()})
		}
	}
	if h, err := os.UserHomeDir(); err == nil {
		add("桌面", filepath.Join(h, "Desktop"))
		add("下载", filepath.Join(h, "Downloads"))
		add("文稿", filepath.Join(h, "Documents"))
		add("个人文件夹", h)
	}
	for _, d := range roots() {
		add(d, d)
	}
	return r
}
