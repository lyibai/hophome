package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/lyibai/hophome/internal/desk"
	"github.com/lyibai/hophome/internal/host"
	"github.com/lyibai/hophome/internal/roster"
	"github.com/lyibai/hophome/internal/say"
)

// desktopProblems 这台电脑的桌面有什么用不了
func desktopProblems() (bad, warn []string) {
	if m := desk.Access(false); len(m) > 0 {
		bad = append(bad, say.F("还缺系统授权：%s", strings.Join(m, "、")))
	}
	if runtime.GOOS != "linux" {
		return
	}
	need := [][2]string{{"parec", "没有 pulseaudio-utils，听不到声音"}}
	if yes, granted, err := desk.Wayland(); err != nil {
		bad = append(bad, say.Err(err))
	} else if yes && !granted {
		warn = append(warn, say.T("还没有存下 Wayland 的长期授权。请在这台电脑的屏幕上同意一次。有些较旧的桌面每次登录后都要同意"))
	} else if !yes {
		need = append(need, [2]string{"xclip", "没有 xclip，剪贴板不能同步"})
		if os.Getenv("DISPLAY") == "" {
			bad = append(bad, say.T("没有找到图形桌面。请登录到桌面以后再运行"))
		}
	}
	for _, x := range need {
		if _, err := exec.LookPath(x[0]); err != nil {
			warn = append(warn, say.T(x[1]))
		}
	}
	return
}

// check 从这台电脑一路查到中继，每一项都说清楚行不行
func check(ctx context.Context, st *host.Store) error {
	n := 0
	good := func(s string) { fmt.Println("✓ " + s) }
	bad := func(s string) { n++; fmt.Println("✗ " + s) }
	c, err := st.Load()
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("还没有设置，请先运行：hophome setup")
	} else if err != nil {
		return err
	}
	running := false
	if free, err := lockFile(filepath.Join(st.Dir, "run.lock")); err != nil {
		running = true
		good(say.T("HopHome 正在运行"))
	} else {
		free()
		bad(say.T("HopHome 没有在运行。请运行 hophome install"))
	}
	if len(c.Devices) == 0 {
		bad(say.T("还没有配对任何设备。运行 hophome pair 显示二维码。"))
	} else {
		good(say.F("已配对 %d 台设备", len(c.Devices)))
	}
	b, w := desktopProblems()
	for _, x := range b {
		bad(x)
	}
	for _, x := range w {
		fmt.Println("! " + x)
	}
	for _, s := range c.Sources() {
		if l, err := roster.Fetch(ctx, s, ""); err != nil {
			bad(say.Err(err))
		} else {
			good(say.F("中继名单「%s」有 %d 台", s.Name, len(l.Relays)))
		}
	}
	if len(c.At()) == 0 {
		bad(say.T("还没有挑到中继。请确认 HopHome 正在运行，并且能上网"))
	}
	reach, udp := 0, 0
	for _, r := range c.At() {
		d, err := knock(ctx, r, c.Mailbox())
		switch {
		case err == nil:
			reach++
			good(say.F("中继 %s 通，来回 %d 毫秒", r, d.Milliseconds()))
		case errors.Is(err, errAbsent) && !running:
			reach++
			good(say.F("中继 %s 通，来回 %d 毫秒", r, d.Milliseconds()))
		default:
			bad(say.F("中继 %s：%s", r, say.Err(err)))
		}
		u, err := url.Parse(r)
		if err != nil {
			continue
		}
		if _, err := askSTUN(net.JoinHostPort(u.Hostname(), "3478")); err == nil {
			udp++
		}
	}
	if reach > 0 && udp == 0 && len(c.STUN) == 0 {
		fmt.Println("! " + say.T("UDP 不通，可能很难直连，会多走中继。请检查中继的 UDP 3478 有没有放行，或这里的网络是不是限制了 UDP"))
	}
	if err := webpage(ctx, c.Page); err != nil {
		bad(say.F("操作界面 %s：%s", c.Page, say.Err(err)))
	} else {
		good(say.F("操作界面 %s 能打开", c.Page))
	}
	if n > 0 {
		return errors.New(say.F("有 %d 项需要处理", n))
	}
	fmt.Println(say.T("这台电脑这边没有发现问题。如果还是连不上，请检查手机或另一台电脑的网络"))
	return nil
}

var errAbsent = errors.New("能打开，但这台电脑没有挂上号。请稍等几秒再试，或重新启动 HopHome")

// knock 像操作端那样去找自己，确认中继真的能找到这台电脑
func knock(ctx context.Context, base, box string) (time.Duration, error) {
	c, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	var d time.Duration
	for range 2 { // 第二次才是往返时间，第一次还包含建立连接
		t := time.Now()
		q, err := http.NewRequestWithContext(c, "GET", base+"/v1/status", nil)
		if err != nil {
			return 0, err
		}
		r, err := http.DefaultClient.Do(q)
		if err != nil {
			return 0, errors.New(say.F("连不上：%v", errors.Unwrap(err)))
		}
		io.Copy(io.Discard, io.LimitReader(r.Body, 64<<10))
		r.Body.Close()
		if r.StatusCode != 200 {
			return 0, errors.New("这个地址不是 HopHome 中继")
		}
		d = time.Since(t)
	}
	ws, err := host.Dial(c, base, "/v1/to/"+box)
	if err != nil {
		return d, errors.New("网页能打开，但 WebSocket 不通。前面有反向代理时，请让它支持 WebSocket")
	}
	defer ws.CloseNow()
	w, end := context.WithTimeout(c, time.Second)
	defer end()
	_, _, err = ws.Read(w) // 能找到时会一直等我们先说话
	switch websocket.CloseStatus(err) {
	case 4404:
		return d, errAbsent
	case 4403:
		return d, errors.New("这台中继只给它的主人用")
	case 4429:
		return d, errors.New("中继太忙")
	}
	return max(d, time.Millisecond), nil
}

func webpage(ctx context.Context, u string) error {
	c, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	q, err := http.NewRequestWithContext(c, "GET", strings.TrimRight(u, "/")+"/", nil)
	if err != nil {
		return err
	}
	r, err := http.DefaultClient.Do(q)
	if err != nil {
		return errors.New(say.F("连不上：%v", errors.Unwrap(err)))
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if r.StatusCode != 200 || !strings.Contains(string(b), "app.js") {
		return errors.New("这里没有操作界面。分享的中继默认不提供，请用 hophome setup -page 改成别的网址")
	}
	return nil
}
