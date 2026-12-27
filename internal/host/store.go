// Package host 被远程的电脑：保存自己的身份和已配对的设备，判断谁能连入、能做什么。
package host

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lyibai/hophome/internal/e2e"
	"github.com/lyibai/hophome/internal/relay"
	"github.com/lyibai/hophome/internal/roster"

	"github.com/lyibai/hophome/internal/say"
)

// Device 一台已配对的设备
type Device struct {
	Key      []byte    `json:"key"` // 对方的长期公钥
	Name     string    `json:"name"`
	ViewOnly bool      `json:"view_only,omitempty"`
	NoClip   bool      `json:"no_clip,omitempty"`
	NoFiles  bool      `json:"no_files,omitempty"`
	NoShell  bool      `json:"no_shell,omitempty"`
	Bridge   bool      `json:"bridge"` // 可以借这台电脑的网络，中转到它自己的其他设备
	Added    time.Time `json:"added"`
	Seen     time.Time `json:"seen,omitzero"` // 上次连入，之后新配对的设备会告诉它
}

// ID 给人看和输入用的短编号
func (d Device) ID() string { h := sha256.Sum256(d.Key); return hex.EncodeToString(h[:4]) }

// same 权限有没有变
func (d Device) same(o Device) bool {
	return d.ViewOnly == o.ViewOnly && d.NoClip == o.NoClip && d.NoFiles == o.NoFiles && d.NoShell == o.NoShell && d.Bridge == o.Bridge
}

// Invite 一次性的配对口令，写在二维码里
type Invite struct {
	Secret   []byte    `json:"secret"`
	Until    time.Time `json:"until"`
	ViewOnly bool      `json:"view_only,omitempty"`

	By *Device `json:"by,omitempty"` // 由哪台已配对的设备发出。新设备的权限不会比它多，它被移除时口令也作废
}

type Config struct {
	Name    string          `json:"name"`
	Seed    []byte          `json:"seed"`            // 端到端加密用的长期私钥
	Rendez  []byte          `json:"rendez"`          // 只用来在中继上挂号的私钥
	Relays  []string        `json:"relays"`          // 自己指定的中继；填了就不用名单里的
	Lists   []roster.Source `json:"lists,omitempty"` // 中继名单，可以有几份；不填就用软件自带的
	Using   []string        `json:"using,omitempty"` // 从名单里挑中、正在用的，由后台程序写
	Vouch   string          `json:"vouch,omitempty"` // 贡献凭证
	Port    int             `json:"port,omitempty"`  // 固定的 UDP 端口，并请路由器打开它；0 是不用
	Page    string          `json:"page"`            // 操作界面的网址
	STUN    []string        `json:"stun,omitempty"`
	Devices []Device        `json:"devices"`
	Invite  *Invite         `json:"invite,omitempty"`
	Temp    bool            `json:"temp,omitempty"` // 临时协助用的一次性身份
}

func (c *Config) Key() e2e.Key {
	pub, _ := public(c.Seed)
	return e2e.Key{Private: c.Seed, Public: pub}
}
func (c *Config) Rendezvous() ed25519.PrivateKey { return ed25519.NewKeyFromSeed(c.Rendez) }
func (c *Config) Mailbox() string {
	return relay.ID(c.Rendezvous().Public().(ed25519.PublicKey))
}

// At 现在能在哪些中继上找到这台电脑
func (c *Config) At() []string {
	if len(c.Relays) > 0 {
		return c.Relays
	}
	return c.Using
}

// Sources 中继名单从哪里来
func (c *Config) Sources() []roster.Source {
	if len(c.Relays) > 0 {
		return nil
	}
	if len(c.Lists) > 0 {
		return c.Lists
	}
	return roster.Default()
}

func (c *Config) stun() []string {
	if len(c.STUN) > 0 {
		return c.STUN
	}
	r := []string{}
	for _, x := range c.At() {
		if u, err := url.Parse(x); err == nil && len(r) < 3 {
			r = append(r, "stun:"+net.JoinHostPort(u.Hostname(), "3478"))
		}
	}
	return r
}

func (c *Config) Find(key []byte) *Device {
	for i := range c.Devices {
		if string(c.Devices[i].Key) == string(key) {
			return &c.Devices[i]
		}
	}
	return nil
}

// Store 存在本机的一个文件里，只有当前用户能读。命令行和后台程序都会改它，所以每次改都加锁、重新读
type Store struct {
	Dir    string
	Sealed bool // 目录的权限已经设好，新文件照着继承；几个身份共用时不能改成只给其中一个
	mu     sync.Mutex
}

func (s *Store) file() string { return filepath.Join(s.Dir, "hophome.json") }

func (s *Store) Load() (*Config, error) {
	b, err := os.ReadFile(s.file())
	if err != nil {
		return nil, err
	}
	c := &Config{}
	if err = json.Unmarshal(b, c); err == nil && (len(c.Seed) != 32 || len(c.Rendez) != ed25519.SeedSize) {
		err = errors.New("配置文件不完整：" + s.file())
	}
	return c, err
}

// Init 没有配置时新建身份
func (s *Store) Init(name string) (*Config, error) {
	if c, err := s.Load(); err == nil || !errors.Is(err, os.ErrNotExist) {
		return c, err
	}
	k, err := e2e.NewKey()
	if err != nil {
		return nil, err
	}
	seed := make([]byte, ed25519.SeedSize)
	if _, err = rand.Read(seed); err != nil {
		return nil, err
	}
	c := &Config{Name: name, Seed: k.Private, Rendez: seed, Relays: []string{}, Devices: []Device{}}
	return c, s.save(c)
}

func (s *Store) save(c *Config) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	t := s.file() + ".new"
	if err := os.WriteFile(t, b, 0o600); err != nil {
		return err
	}
	if !s.Sealed {
		protect(t)
	}
	return os.Rename(t, s.file())
}

func (s *Store) lock() (func(), error) {
	p := s.file() + ".lock"
	for i := 0; i < 100; i++ {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			f.Close()
			return func() { os.Remove(p) }, nil
		}
		if st, e := os.Stat(p); e == nil && time.Since(st.ModTime()) > 10*time.Second { // 上次没来得及删
			os.Remove(p)
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil, errors.New("配置文件正被占用")
}

// Edit 改配置。f 返回错误时不保存
func (s *Store) Edit(f func(*Config) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	free, err := s.lock()
	if err != nil {
		return err
	}
	defer free()
	c, err := s.Load()
	if err != nil {
		return err
	}
	if err = f(c); err != nil {
		return err
	}
	return s.save(c)
}

// NewInvite 换一个新的配对口令，旧的立刻作废
func (s *Store) NewInvite(view bool, ttl time.Duration) (*Config, error) {
	return s.invite(ttl, func(*Config) (*Invite, error) { return &Invite{ViewOnly: view}, nil })
}

// InviteBy 已配对的设备请另一台设备进来，不用人在电脑旁边
func (s *Store) InviteBy(key []byte, ttl time.Duration) (*Config, error) {
	return s.invite(ttl, func(c *Config) (*Invite, error) {
		d := c.Find(key)
		if d == nil || d.ViewOnly {
			return nil, errUnknown
		}
		by := *d
		return &Invite{By: &by}, nil
	})
}

func (s *Store) invite(ttl time.Duration, mk func(*Config) (*Invite, error)) (*Config, error) {
	var out *Config
	err := s.Edit(func(c *Config) error {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return err
		}
		n, err := mk(c)
		if err != nil {
			return err
		}
		n.Secret, n.Until = b, time.Now().Add(ttl)
		c.Invite, out = n, c
		return nil
	})
	return out, err
}

// Link 配对链接。口令放在 # 后面，浏览器不会把它发给网站
func (c *Config) Link() string {
	m := map[string]any{"v": 1, "k": base64.RawURLEncoding.EncodeToString(c.Key().Public), "m": c.Mailbox(), "s": base64.RawURLEncoding.EncodeToString(c.Invite.Secret), "r": c.At()}
	if l := c.Sources(); l != nil {
		m["l"] = l
	}
	if c.Temp {
		m["t"] = 1
	}
	b, _ := json.Marshal(m)
	return strings.TrimRight(c.Page, "/") + "/#p=" + base64.RawURLEncoding.EncodeToString(b)
}

/* ---- 连接记录：只存本机，不上传 ---- */

type Record struct {
	At     time.Time `json:"at"`
	Device string    `json:"device"`
	Name   string    `json:"name"`
	What   string    `json:"what"`
}

func (s *Store) logFile() string { return filepath.Join(s.Dir, "connections.log") }

func (s *Store) Log(d Device, what string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, err := os.Stat(s.logFile()); err == nil && st.Size() > 1<<20 {
		os.Rename(s.logFile(), s.logFile()+".1")
	}
	f, err := os.OpenFile(s.logFile(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	b, _ := json.Marshal(Record{time.Now(), d.ID(), d.Name, what})
	f.Write(append(b, '\n'))
}

func (s *Store) Records() (r []Record) {
	for _, n := range []string{s.logFile() + ".1", s.logFile()} {
		f, err := os.Open(n)
		if err != nil {
			continue
		}
		for sc := bufio.NewScanner(f); sc.Scan(); {
			var x Record
			if json.Unmarshal(sc.Bytes(), &x) == nil {
				r = append(r, x)
			}
		}
		f.Close()
	}
	return
}

func (s *Store) ClearRecords() error {
	os.Remove(s.logFile() + ".1")
	if err := os.Remove(s.logFile()); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Remove 移除一台设备，正在进行的连接会在几秒内断开
func (s *Store) Remove(id string) error {
	return s.Edit(func(c *Config) error {
		n := len(c.Devices)
		c.Devices = slices.DeleteFunc(c.Devices, func(d Device) bool { return d.ID() == id })
		if len(c.Devices) == n {
			return errors.New(say.F("没有编号为 %s 的设备", id))
		}
		if c.Invite != nil && c.Invite.By != nil && c.Invite.By.ID() == id {
			c.Invite = nil
		}
		return nil
	})
}
