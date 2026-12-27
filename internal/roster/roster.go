// Package roster 中继名单。名单是一个带签名的静态文件，可以放在任何地方：改过一个字就核对不上。
package roster

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lyibai/hophome/internal/say"
)

// Entry 一台中继
type Entry struct {
	URL    string `json:"url"`
	Owner  string `json:"owner"`            // 谁提供的。一台电脑不会全挂在同一个人的中继上
	Region string `json:"region,omitempty"` // 大致地区，给人看
	Key    []byte `json:"key,omitempty"`    // 贡献者的公钥，他自己的电脑在繁忙时优先
}

type List struct {
	Name   string    `json:"name"`
	At     time.Time `json:"at"`
	Until  time.Time `json:"until"` // 过期后不再采用，防止有人一直给旧名单
	Relays []Entry   `json:"relays"`
}

type signed struct {
	List []byte `json:"list"`
	Sig  []byte `json:"sig"`
}

// Source 去哪里取、用哪把公钥核对
type Source struct {
	Name string   `json:"name"`
	URLs []string `json:"urls"`
	Key  []byte   `json:"key"`
}

const tag = "hophome-list-v1|"

func Sign(k ed25519.PrivateKey, l List) ([]byte, error) {
	if err := l.check(); err != nil {
		return nil, err
	}
	b, err := json.Marshal(l)
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(signed{b, ed25519.Sign(k, append([]byte(tag), b...))}, "", " ")
}

func (l List) check() error {
	seen := map[string]bool{}
	for _, e := range l.Relays {
		u, err := url.Parse(e.URL)
		if err != nil || u.Host == "" || (u.Scheme != "https" && !Local(u.Hostname())) || strings.HasSuffix(e.URL, "/") || u.Path != "" || u.RawQuery != "" {
			return errors.New(say.F("中继地址不对：%s", e.URL))
		}
		if e.Owner == "" {
			return errors.New(say.F("%s 没有写是谁提供的", e.URL))
		}
		if seen[e.URL] {
			return errors.New(say.F("%s 重复了", e.URL))
		}
		seen[e.URL] = true
	}
	if !l.Until.After(l.At) {
		return errors.New("过期时间不对")
	}
	return nil
}

// Local 本机地址不需要 HTTPS，只用来测试
func Local(h string) bool { return h == "localhost" || h == "127.0.0.1" || h == "::1" }

var ErrSig = errors.New("名单的签名不对")

func Open(key, b []byte, now time.Time) (*List, error) {
	var s signed
	if json.Unmarshal(b, &s) != nil || len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, append([]byte(tag), s.List...), s.Sig) {
		return nil, ErrSig
	}
	var l List
	if err := json.Unmarshal(s.List, &l); err != nil {
		return nil, err
	}
	if err := l.check(); err != nil {
		return nil, err
	}
	if now.After(l.Until) {
		return nil, errors.New("名单已经过期")
	}
	return &l, nil
}

// Fetch 几个网址都取一遍，用最新的那份。file 是上次取到的，都取不到时先用它；比它旧的不要
func Fetch(ctx context.Context, s Source, file string) (*List, error) {
	var best *List
	var raw []byte
	err := errors.New("没有可用的名单")
	try := func(b []byte, e error) {
		var l *List
		if e == nil {
			l, e = Open(s.Key, b, time.Now())
		}
		if e != nil {
			err = e
		} else if best == nil || l.At.After(best.At) {
			best, raw = l, b
		}
	}
	old, e := os.ReadFile(file)
	try(old, e)
	for _, u := range s.URLs {
		try(get(ctx, u))
	}
	if best == nil {
		return nil, fmt.Errorf("名单「%s」：%w", s.Name, err)
	}
	if file != "" && string(raw) != string(old) {
		os.WriteFile(file, raw, 0o600)
	}
	return best, nil
}

func get(ctx context.Context, u string) ([]byte, error) {
	c, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	q, err := http.NewRequestWithContext(c, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	r, err := http.DefaultClient.Do(q)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, errors.New(r.Status)
	}
	return io.ReadAll(io.LimitReader(r.Body, 4<<20))
}

// ByRule 电脑和操作端各自按同一规则算出要去哪几台中继碰头，不用事先商量。
// 名单增减一台时，绝大多数电脑的结果不变。网页里的 web/roster.js 要和这里一致
func ByRule(mailbox string, es []Entry, n int) []Entry {
	s := make([]Entry, len(es))
	copy(s, es)
	h := func(e Entry) string { x := sha256.Sum256([]byte(mailbox + "|" + e.URL)); return string(x[:]) }
	slices.SortFunc(s, func(a, b Entry) int { return strings.Compare(h(a), h(b)) })
	return apart(s, n)
}

// apart 按顺序取 n 台，尽量不属于同一个人
func apart(es []Entry, n int) (r []Entry) {
	own := map[string]bool{}
	for _, e := range es {
		if len(r) < n && !own[e.Owner] {
			own[e.Owner] = true
			r = append(r, e)
		}
	}
	return
}

// Nearest 实测一遍，取最快的 n 台
func Nearest(ctx context.Context, es []Entry, n int) []Entry {
	type res struct {
		e Entry
		d time.Duration
	}
	var mu sync.Mutex
	var rs []res
	var wg sync.WaitGroup
	gate := make(chan struct{}, 16)
	for _, e := range es {
		wg.Add(1)
		go func() {
			defer wg.Done()
			gate <- struct{}{}
			defer func() { <-gate }()
			d := time.Duration(0)
			for range 2 { // 第一次包含建立连接，第二次才是往返时间
				t := time.Now()
				if _, err := get(ctx, e.URL+"/v1/status"); err != nil {
					return
				}
				d = time.Since(t)
			}
			mu.Lock()
			rs = append(rs, res{e, d})
			mu.Unlock()
		}()
	}
	wg.Wait()
	slices.SortFunc(rs, func(a, b res) int { return int(a.d - b.d) })
	s := make([]Entry, len(rs))
	for i, r := range rs {
		s[i] = r.e
	}
	return apart(s, n)
}

/* ---- 贡献凭证：证明一台电脑属于某个贡献者 ---- */

const vouch = "hophome-vouch-v1|"

// Vouch 用中继自己的密钥给一台电脑开凭证。mailbox 是那台电脑的随机编号
func Vouch(k ed25519.PrivateKey, mailbox string) string {
	return base64.RawURLEncoding.EncodeToString(append(slices.Clone(k.Public().(ed25519.PublicKey)), ed25519.Sign(k, []byte(vouch+mailbox))...))
}

// Vouched 凭证有效时返回贡献者的公钥
func Vouched(v, mailbox string) []byte {
	b, err := base64.RawURLEncoding.DecodeString(v)
	if err != nil || len(b) != ed25519.PublicKeySize+ed25519.SignatureSize || !ed25519.Verify(b[:32], []byte(vouch+mailbox), b[32:]) {
		return nil
	}
	return b[:32]
}
