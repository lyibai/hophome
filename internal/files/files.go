// Package files 传文件：列目录、下载、上传、改名、删除。用当前登录用户的身份，能看到的和他自己打开时一样
package files

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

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
	All  bool   `json:"all"` // 建文件夹时，上层没有的一起建，已经有了也行
	At   int64  `json:"at"`  // 下载从这里接着传
	Mod  int64  `json:"mod"` // 接着传时，文件要还是这个时间的那一份
	Key  string `json:"key"` // 上传的编号；断线后凭它接着传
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
	keep      bool // 断线后留着没传完的，等对方回来接着传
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
		for id, u := range s.ups {
			if u.keep {
				u.f.Close()
			} else {
				s.drop(id)
			}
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
		return s.get(m, p)
	case "put":
		return s.put(m, p)
	case "mkdir":
		mk := os.Mkdir
		if m.All {
			mk = os.MkdirAll
		}
		if err := mk(p, 0o755); err != nil {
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
			if st, err := e.Info(); err == nil && st.Mode().IsRegular() && time.Since(st.ModTime()) > partKeep { // 一直没回来接着传
				os.Remove(filepath.Join(p, e.Name()))
			}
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

// pump 把写进来的内容切成块发给对方
type pump struct {
	s   *service
	ctx context.Context
	id  uint32
	off int64
}

func (p *pump) Write(b []byte) (n int, err error) {
	for len(b) > 0 {
		if err = p.ctx.Err(); err != nil {
			return
		}
		k := min(len(b), block)
		m := make([]byte, head+k)
		m[0] = wire.File
		binary.BigEndian.PutUint32(m[1:], p.id)
		binary.BigEndian.PutUint64(m[5:], uint64(p.off))
		copy(m[head:], b[:k])
		if err = p.s.c.Send(m); err != nil {
			return
		}
		b, n, p.off = b[k:], n+k, p.off+int64(k)
	}
	return
}

func (s *service) get(m req, p string) error {
	st, err := os.Stat(p)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() && !st.IsDir() { // 设备、管道会一直读不完
		return errors.New("这不是普通文件")
	}
	var f *os.File
	if !st.IsDir() {
		if f, err = os.Open(p); err != nil {
			return err
		}
		if m.At > 0 {
			if m.At > st.Size() || m.Mod != st.ModTime().UnixMilli() {
				f.Close()
				return errors.New("这个文件已经变了，请重新下载")
			}
			if _, err = f.Seek(m.At, io.SeekStart); err != nil {
				f.Close()
				return err
			}
		}
	}
	ctx, stop := context.WithCancel(s.ctx)
	s.mu.Lock()
	if len(s.gets) >= 4 || s.gets[m.ID] != nil {
		s.mu.Unlock()
		stop()
		if f != nil {
			f.Close()
		}
		return errors.New("同时下载的文件太多")
	}
	s.gets[m.ID] = stop
	s.mu.Unlock()
	r := map[string]any{"t": "get", "id": m.ID, "size": st.Size(), "mod": st.ModTime().UnixMilli(), "name": filepath.Base(p)}
	if f == nil {
		r["size"] = 0 // 打包好才知道
	}
	s.json(r)
	go func() {
		defer func() { stop(); s.mu.Lock(); delete(s.gets, m.ID); s.mu.Unlock() }()
		w, skip := &pump{s: s, ctx: ctx, id: m.ID, off: m.At}, 0
		var err error
		if f == nil {
			skip, err = pack(w, p)
		} else {
			_, err = io.CopyBuffer(w, struct{ io.Reader }{f}, make([]byte, block))
			f.Close()
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.fail(m.ID, err)
			return
		}
		s.json(map[string]any{"t": "done", "id": m.ID, "size": w.off, "skip": skip})
	}()
	return nil
}

// pack 边读边打包成 zip，不在硬盘上留临时文件。不跟着快捷方式走，免得绕圈；读不了的跳过
func pack(w io.Writer, dir string) (skip int, err error) {
	b := bufio.NewWriterSize(w, block)
	z := zip.NewWriter(b)
	if dir, err = filepath.EvalSymlinks(dir); err != nil { // 「文稿」这类文件夹本身可能就是个快捷方式
		return
	}
	root := filepath.Dir(dir)
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			skip++
			return nil
		}
		n, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if n = filepath.ToSlash(n); d.IsDir() {
			if n != "." {
				_, err = z.Create(n + "/")
			}
			return err
		}
		if !d.Type().IsRegular() || strings.HasSuffix(n, partExt) {
			return nil
		}
		st, err := d.Info()
		if err != nil {
			skip++
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			skip++
			return nil
		}
		defer f.Close()
		o, err := z.CreateHeader(&zip.FileHeader{Name: n, Method: zip.Store, Modified: st.ModTime()})
		if err != nil {
			return err
		}
		_, err = io.Copy(o, f)
		return err
	})
	if err == nil {
		err = z.Close()
	}
	if err == nil {
		err = b.Flush()
	}
	return
}

const (
	partExt  = ".hophome-part"
	partKeep = 24 * time.Hour
)

// partKey 上传的编号会用在文件名里，只收 32 个十六进制字符
var partKey = regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString

func (s *service) put(m req, p string) error {
	if m.Size < 0 || s.ups[m.ID] != nil || len(s.ups) >= 4 {
		return errors.New("同时上传的文件太多")
	}
	if st, err := os.Stat(p); err == nil && (!m.Over || !st.Mode().IsRegular()) {
		return fs.ErrExist
	}
	f, got, err := part(p, m.Key, m.Size)
	if err != nil {
		return err
	}
	s.ups[m.ID] = &upload{f: f, part: f.Name(), to: p, size: m.Size, got: got, told: got, over: m.Over, keep: m.Key != ""}
	s.json(map[string]any{"t": "go", "id": m.ID, "at": got})
	if m.Size == got {
		if err := s.finish(m.ID); err != nil {
			s.drop(m.ID)
			return err
		}
	}
	return nil
}

// part 打开还没传完的那一份，没有就新建。got 是已经有了多少
func part(p, key string, size int64) (f *os.File, got int64, err error) {
	if key == "" {
		f, err = os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+".*"+partExt)
		return
	}
	if !partKey(key) {
		return nil, 0, errPath
	}
	n := filepath.Join(filepath.Dir(p), "."+key+partExt)
	if st, e := os.Lstat(n); e == nil && st.Mode().IsRegular() && st.Size() <= size {
		if f, err = os.OpenFile(n, os.O_WRONLY, 0); err != nil {
			return nil, 0, err
		}
		if got, err = f.Seek(0, io.SeekEnd); err != nil {
			f.Close()
		}
		return
	}
	f, err = os.OpenFile(n, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	return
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
