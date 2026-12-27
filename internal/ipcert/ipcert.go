// Package ipcert 给没有域名的中继申请 IP 地址证书。
// 证书只有几天有效期，所以一直在后台续；验证走 80 端口。
package ipcert

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/acme"

	"github.com/lyibai/hophome/internal/say"
)

type Manager struct {
	IP        net.IP
	Dir       string       // 账号私钥和证书存在这里
	Directory string       // 签发机构，不填就用 Let's Encrypt
	Client    *http.Client // 测试用

	mu    sync.RWMutex
	cert  *tls.Certificate
	reply map[string]string
}

// Handler 回答签发机构在 80 端口上的验证，其他请求转去 HTTPS
func (m *Manager) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		m.mu.RLock()
		v, ok := m.reply[q.URL.Path]
		m.mu.RUnlock()
		if ok {
			w.Write([]byte(v))
			return
		}
		if strings.HasPrefix(q.URL.Path, "/.well-known/") {
			http.NotFound(w, q)
			return
		}
		h := m.IP.String()
		if m.IP.To4() == nil {
			h = "[" + h + "]"
		}
		http.Redirect(w, q, "https://"+h+q.URL.Path, http.StatusFound)
	})
}

func (m *Manager) TLS() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1"}, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		m.mu.RLock()
		defer m.mu.RUnlock()
		if m.cert == nil {
			return nil, errors.New("证书还没申请到")
		}
		return m.cert, nil
	}}
}

// Run 申请并一直续。剩余不到一半时间就续，失败了过几分钟再试
func (m *Manager) Run(ctx context.Context) {
	if c, err := tls.LoadX509KeyPair(m.file("ip.crt"), m.file("ip.key")); err == nil && c.Leaf != nil && c.Leaf.VerifyHostname(m.IP.String()) == nil && time.Now().Before(c.Leaf.NotAfter) {
		m.set(&c)
	}
	for wait := time.Duration(0); ; {
		if d := m.due(); d > 0 {
			wait = d
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if err := m.Renew(ctx); err != nil {
			log.Print(say.F("没能申请 IP 证书，10 分钟后再试：%s", say.Err(err)))
			wait = 10 * time.Minute
		}
	}
}

func (m *Manager) file(n string) string { return filepath.Join(m.Dir, n) }
func (m *Manager) set(c *tls.Certificate) {
	m.mu.Lock()
	m.cert = c
	m.mu.Unlock()
}

func (m *Manager) due() time.Duration {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.cert == nil {
		return 0
	}
	l := m.cert.Leaf
	return time.Until(l.NotBefore.Add(l.NotAfter.Sub(l.NotBefore) / 2))
}

func keyFile(p string) (*ecdsa.PrivateKey, error) {
	if b, err := os.ReadFile(p); err == nil {
		if q, _ := pem.Decode(b); q != nil {
			return x509.ParseECPrivateKey(q.Bytes)
		}
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	return k, saveKey(p, k)
}

func saveKey(p string, k *ecdsa.PrivateKey) error {
	b, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return err
	}
	return os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: b}), 0o600)
}

func (m *Manager) Renew(ctx context.Context) error {
	ctx, stop := context.WithTimeout(ctx, 3*time.Minute)
	defer stop()
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return err
	}
	ak, err := keyFile(m.file("acme.key"))
	if err != nil {
		return err
	}
	c := &acme.Client{Key: ak, DirectoryURL: m.Directory, HTTPClient: m.Client, UserAgent: "hophome"}
	if c.DirectoryURL == "" {
		c.DirectoryURL = acme.LetsEncryptURL
	}
	if _, err = c.Register(ctx, &acme.Account{}, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return err
	}
	o, err := c.AuthorizeOrder(ctx, acme.IPIDs(m.IP.String()), acme.WithOrderIssuanceProfile("shortlived")) // IP 证书只能用这一档
	if err != nil {
		return err
	}
	for _, u := range o.AuthzURLs {
		if err := m.prove(ctx, c, u); err != nil {
			return err
		}
	}
	if o, err = c.WaitOrder(ctx, o.URI); err != nil {
		return err
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{IPAddresses: []net.IP{m.IP}}, k)
	if err != nil {
		return err
	}
	der, _, err := c.CreateOrderCert(ctx, o.FinalizeURL, csr, true)
	if err != nil { // 有的机构签得慢，又不在回复里带订单地址，这时自己去订单里取
		n, e := c.WaitOrder(ctx, o.URI)
		if e != nil || n.CertURL == "" {
			return err
		}
		if der, err = c.FetchCert(ctx, n.CertURL, true); err != nil {
			return err
		}
	}
	leaf, err := x509.ParseCertificate(der[0])
	if err != nil {
		return err
	}
	if err = leaf.VerifyHostname(m.IP.String()); err != nil {
		return err
	}
	var p []byte
	for _, d := range der {
		p = append(p, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: d})...)
	}
	m.set(&tls.Certificate{Certificate: der, PrivateKey: crypto.PrivateKey(k), Leaf: leaf})
	log.Print(say.F("IP 证书已更新，有效到 %s", leaf.NotAfter.Local().Format("02/01/2006 15:04")))
	if err = saveKey(m.file("ip.key"), k); err != nil {
		return err
	}
	return os.WriteFile(m.file("ip.crt"), p, 0o600)
}

func (m *Manager) prove(ctx context.Context, c *acme.Client, u string) error {
	a, err := c.GetAuthorization(ctx, u)
	if err != nil || a.Status == acme.StatusValid {
		return err
	}
	for _, ch := range a.Challenges {
		if ch.Type != "http-01" {
			continue
		}
		v, err := c.HTTP01ChallengeResponse(ch.Token)
		if err != nil {
			return err
		}
		p := c.HTTP01ChallengePath(ch.Token)
		m.mu.Lock()
		if m.reply == nil {
			m.reply = map[string]string{}
		}
		m.reply[p] = v
		m.mu.Unlock()
		defer func() { m.mu.Lock(); delete(m.reply, p); m.mu.Unlock() }()
		if _, err = c.Accept(ctx, ch); err != nil {
			return err
		}
		_, err = c.WaitAuthorization(ctx, u)
		return err
	}
	return errors.New("签发机构没有给出能用的验证方式")
}
