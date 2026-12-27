package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"time"

	"github.com/lyibai/hophome/internal/say"
	"github.com/lyibai/hophome/web"
)

// uiPort 不能随便换：浏览器按网址存配对，换了端口就要重新配对
const uiPort = 47655

// openUI 从这台电脑去远程别的电脑。界面就在程序里，不用信任提供网页的网站
func openUI(ctx context.Context, port int, show bool) error {
	at := fmt.Sprintf("localhost:%d", port)
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		c := http.Client{Timeout: 2 * time.Second}
		if r, e := c.Get("http://" + at + "/hophome"); e == nil {
			r.Body.Close()
			if r.StatusCode == http.StatusNoContent { // 已经开着一个
				if show {
					browse("http://" + at)
				}
				fmt.Println(say.F("操作界面：%s", "http://"+at))
				return nil
			}
		}
		return errors.New(say.F("端口 %d 被别的程序占用了", port))
	}
	page := web.Handler()
	h := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		switch {
		case q.Host != at && q.Host != fmt.Sprintf("127.0.0.1:%d", port): // 别的网站把域名指到本机来
			http.Error(w, "wrong host", http.StatusMisdirectedRequest)
		case q.URL.Path == "/hophome":
			w.WriteHeader(http.StatusNoContent)
		case q.Host != at: // 两种写法存的配对不通用，统一成一种
			http.Redirect(w, q, "http://"+at+"/", http.StatusFound)
		default:
			page.ServeHTTP(w, q)
		}
	})}
	go func() { <-ctx.Done(); h.Close() }()
	fmt.Println(say.F("操作界面：%s", "http://"+at))
	fmt.Println(say.T("配对只存在你打开它的浏览器里。用完按 Ctrl+C 或关掉这个窗口。"))
	if show {
		browse("http://" + at)
	}
	if err = h.Serve(l); ctx.Err() != nil {
		return nil
	}
	return err
}

func browse(u string) {
	c := exec.Command("xdg-open", u)
	switch runtime.GOOS {
	case "windows":
		c = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	case "darwin":
		c = exec.Command("open", u)
	}
	if c.Start() == nil {
		go c.Wait()
	}
}
