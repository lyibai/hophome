package relay

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// 两台中继接力：操作端连离自己近的一台，由它再连电脑挂号的那一台。
// 只能去名单里的中继，也只能接到「找电脑」这一个接口，不能拿来访问别的网站，也不能再转第三次。
// 后一台只看得到前一台的地址，看不到操作端的。

const (
	hopHead = "Hop-Relay"
	hopTag  = "hophome-hop-v1|"
)

// pass 前一台中继证明自己是谁：公钥、时间、签名
func pass(k ed25519.PrivateKey, host string, now time.Time) string {
	t := binary.BigEndian.AppendUint64(nil, uint64(now.Unix()))
	b := append([]byte(k.Public().(ed25519.PublicKey)), t...)
	return base64.RawURLEncoding.EncodeToString(append(b, ed25519.Sign(k, append([]byte(hopTag+host+"|"), t...))...))
}

// passed 是不是认识的中继转来的。是的话，同一来源的上限就不该按它的地址算：它后面有很多人
func (r *Relay) passed(q *http.Request) bool {
	b, err := base64.RawURLEncoding.DecodeString(q.Header.Get(hopHead))
	if err != nil || len(b) != 32+8+64 || r.rankKey(b[:32]) == stranger {
		return false
	}
	at := time.Unix(int64(binary.BigEndian.Uint64(b[32:40])), 0)
	return time.Since(at).Abs() < 5*time.Minute && ed25519.Verify(b[:32], append([]byte(hopTag+q.Host+"|"), b[32:40]...), b[40:])
}

// straight 不跟着跳转走：名单里的中继不能把我们引到别处，比如服务器的内网
var straight = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// via 替操作端去 next 那台中继找电脑
func (r *Relay) via(q *http.Request, ws *websocket.Conn, next, id, ip string) {
	u, err := url.Parse(next)
	if err != nil || r.Peers == nil || !r.Peers(next) || r.Private {
		ws.Close(4403, "unknown relay")
		return
	}
	r.mu.Lock()
	full := !r.admit(&host{rank: stranger}, "", ip)
	if !full {
		r.live++
		r.each["i"+ip]++
	}
	r.mu.Unlock()
	if full {
		ws.Close(4429, "busy")
		return
	}
	defer r.leave("", ip)
	c, stop := context.WithTimeout(q.Context(), 10*time.Second)
	h := http.Header{}
	if r.Seed != nil {
		h.Set(hopHead, pass(r.Seed, u.Host, time.Now()))
	}
	to, _, err := websocket.Dial(c, "ws"+strings.TrimPrefix(next, "http")+"/v1/to/"+url.PathEscape(id), &websocket.DialOptions{HTTPClient: straight, HTTPHeader: h, CompressionMode: websocket.CompressionDisabled})
	stop()
	if err != nil {
		ws.Close(4408, "no answer")
		return
	}
	defer to.CloseNow()
	to.SetReadLimit(maxFrame)
	r.pipe(q.Context(), ws, to, false)
}

// leave 一个会话结束了
func (r *Relay) leave(id, ip string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.live--
	for _, k := range []string{"h" + id, "i" + ip} {
		if r.each[k]--; r.each[k] <= 0 {
			delete(r.each, k)
		}
	}
}
