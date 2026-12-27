//go:build cgo

package platform

import (
	"io"
	"maps"
	"os"
	"slices"
	"sync"
	"syscall"
	"time"
)

// wlClip 用 data-control 接口读写剪贴板。Sway 这类桌面用它；KDE 的授权窗口不管剪贴板，也用它
type wlClip struct {
	c        *wlConn
	mgr, dev uint32
	mu       sync.Mutex
	offers   map[uint32][]string
	cur      uint32 // 现在剪贴板里的内容，0 是空的
	src      uint32 // 我们放进去的，还没被别人换掉
	mine     string
	seq      int
	given    func() // 有程序取走了我们放的文字
}

func openClip(w *wlrSession, seat uint32) *wlClip {
	for _, n := range []string{"ext_data_control_manager_v1", "zwlr_data_control_manager_v1"} {
		if m := w.bind(n, 1, nil); m != 0 {
			s := &wlClip{c: w.c, mgr: m, offers: map[uint32][]string{}}
			s.dev = w.c.add(s.onclip)
			w.c.send(m, 1, s.dev, seat)
			return s
		}
	}
	return nil
}

func (s *wlClip) onclip(e *wlEvent) {
	id := e.u()
	s.mu.Lock()
	defer s.mu.Unlock()
	switch e.op {
	case 0:
		s.offers[id] = nil
		s.c.listen(id, func(e *wlEvent) {
			if e.op == 0 {
				m := e.s()
				s.mu.Lock()
				if len(s.offers[id]) < 64 {
					s.offers[id] = append(s.offers[id], m)
				}
				s.mu.Unlock()
			}
		})
	case 1:
		if s.src == 0 {
			s.seq++
		}
		for o := range maps.Clone(s.offers) { // 旧的用不到了
			if o != id {
				delete(s.offers, o)
				s.c.send(o, 1)
			}
		}
		s.cur = id
	}
}

func (s *wlClip) read(mime string, limit int64) []byte {
	var p [2]int
	if syscall.Pipe2(p[:], syscall.O_CLOEXEC) != nil {
		return nil
	}
	s.mu.Lock()
	id := s.cur
	if id != 0 {
		s.c.send(id, 0, mime, wlFD(p[1]))
	}
	s.mu.Unlock()
	syscall.Close(p[1])
	syscall.SetNonblock(p[0], true)
	f := os.NewFile(uintptr(p[0]), "clip")
	defer f.Close()
	if id == 0 {
		return nil
	}
	f.SetReadDeadline(time.Now().Add(2 * time.Second))
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil
	}
	return b
}

func (s *wlClip) has(want ...string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range want {
		if slices.Contains(s.offers[s.cur], m) {
			return m
		}
	}
	return ""
}

func (s *wlClip) clipText() string {
	s.mu.Lock()
	if s.src != 0 {
		defer s.mu.Unlock()
		return s.mine
	}
	s.mu.Unlock()
	if m := s.has(textMIME, "UTF8_STRING", "text/plain"); m != "" {
		return string(s.read(m, 1<<20))
	}
	return ""
}

func (s *wlClip) clipPNG() []byte {
	if s.has("image/png") == "" {
		return nil
	}
	return s.read("image/png", 8<<20)
}

func (s *wlClip) setClip(t string) bool {
	var id uint32
	done := false
	id = s.c.add(func(e *wlEvent) {
		switch e.op {
		case 0:
			e.s()
			fd := e.fd()
			if fd < 0 {
				return
			}
			syscall.SetNonblock(fd, true)
			go func() {
				f := os.NewFile(uintptr(fd), "clip")
				defer f.Close()
				f.SetWriteDeadline(time.Now().Add(5 * time.Second))
				io.WriteString(f, t)
				if s.given != nil {
					s.given()
				}
			}()
		case 1:
			if done { // KDE 会说两次
				return
			}
			done = true
			s.mu.Lock()
			if s.src == id {
				s.src = 0
				s.seq++
			}
			s.mu.Unlock()
			s.c.send(id, 1)
		}
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	s.src, s.mine = id, t
	s.c.send(s.mgr, 0, id)
	for _, m := range []string{textMIME, "text/plain", "UTF8_STRING", "STRING", "TEXT"} {
		s.c.send(id, 0, m)
	}
	s.c.send(s.dev, 0, id)
	return !s.c.dead()
}

func (s *wlClip) clips() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seq
}

func (s *wlClip) canClip() bool { return s != nil && !s.c.dead() }
