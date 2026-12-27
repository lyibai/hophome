package main

import (
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lyibai/hophome/internal/host"
)

// background 后台运行时没有窗口，记录写进文件；每次启动时太大就换一个
func background(st *host.Store) {
	p := filepath.Join(st.Dir, "hophome.log")
	if s, err := os.Stat(p); err == nil && s.Size() > 1<<20 {
		os.Rename(p, p+".1")
	}
	if f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		log.SetOutput(f)
		log.SetFlags(log.LstdFlags)
	}
	detach()
}

func pidFile(st *host.Store) string { return filepath.Join(st.Dir, "run.pid") }

// single 同一份配置只运行一个，否则两个会在中继上互相挤掉
func single(st *host.Store) (func(), error) {
	if err := os.MkdirAll(st.Dir, 0o700); err != nil {
		return nil, err
	}
	free, err := lockFile(filepath.Join(st.Dir, "run.lock"))
	if err != nil {
		return nil, errors.New("HopHome 已经在运行了")
	}
	os.WriteFile(pidFile(st), []byte(strconv.Itoa(os.Getpid())), 0o600)
	return func() { os.Remove(pidFile(st)); free() }, nil
}

// halt 停掉正在运行的那一个。锁空着说明没有在运行，记下的进程号就不能信
func halt(st *host.Store) error {
	for i := 0; ; i++ {
		free, err := lockFile(filepath.Join(st.Dir, "run.lock"))
		if err == nil {
			free()
			return nil
		}
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if b, err := os.ReadFile(pidFile(st)); err == nil && i%20 == 0 {
			if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
				kill(n)
			}
		}
		if i > 50 {
			return errors.New("没能停掉正在运行的 HopHome，请手动关闭后再试")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// copySelf 把自己放到固定的位置
func copySelf(to string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if a, e1 := os.Stat(exe); e1 == nil {
		if b, e2 := os.Stat(to); e2 == nil && os.SameFile(a, b) {
			return nil
		}
	}
	if err = os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	r, err := os.Open(exe)
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := os.OpenFile(to+".new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	if e := w.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(to+".new", to)
}
