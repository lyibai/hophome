// Package signed 带签名的发布清单。更新只认它，不认下载网站
package signed

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lyibai/hophome/internal/say"
)

const tag = "hophome-release-v1|"

type Release struct {
	Version string            `json:"version"`
	Files   map[string]string `json:"files"` // 文件名 → SHA-256
}

type wrap struct {
	Release []byte `json:"release"`
	Sig     []byte `json:"sig"`
}

// Dir 给一个目录里的所有文件生成清单并签名
func Dir(k ed25519.PrivateKey, version, dir string) ([]byte, error) {
	if _, err := parse(version); err != nil {
		return nil, err
	}
	r := Release{version, map[string]string{}}
	es, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range es {
		if e.IsDir() || e.Name() == "release.json" || e.Name() == "SHA256SUMS" {
			continue
		}
		f, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return nil, err
		}
		r.Files[e.Name()] = hex.EncodeToString(h.Sum(nil))
	}
	if len(r.Files) == 0 {
		return nil, errors.New("目录里没有文件")
	}
	b, _ := json.Marshal(r)
	return json.MarshalIndent(wrap{b, ed25519.Sign(k, append([]byte(tag), b...))}, "", " ")
}

func Open(key, b []byte) (*Release, error) {
	var w wrap
	if json.Unmarshal(b, &w) != nil || len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, append([]byte(tag), w.Release...), w.Sig) {
		return nil, errors.New("发布清单的签名不对")
	}
	r := &Release{}
	return r, json.Unmarshal(w.Release, r)
}

func parse(v string) (n [3]int, err error) {
	p := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(p) != 3 {
		return n, errors.New(say.F("版本号要写成 v1.2.3：%s", v))
	}
	for i, x := range p {
		if n[i], err = strconv.Atoi(x); err != nil {
			return n, errors.New(say.F("版本号要写成 v1.2.3：%s", v))
		}
	}
	return
}

// Newer 只往新的更新，拿旧的正式版本来骗也没有用。自己编译的版本没有版本号，任何正式版都算新
func (r *Release) Newer(than string) bool {
	a, err := parse(r.Version)
	if err != nil {
		return false
	}
	b, err := parse(than)
	if err != nil {
		return true
	}
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

// Check 核对下载到的文件
func (r *Release) Check(name string, b []byte) error {
	h := sha256.Sum256(b)
	if w := r.Files[name]; w == "" || w != hex.EncodeToString(h[:]) {
		return errors.New("下载的文件和清单对不上")
	}
	return nil
}

// Replace 换掉正在运行的程序文件。旧的留成 .old，Windows 上运行中的文件只能改名
func Replace(exe string, b []byte) error {
	n, old := exe+".new", exe+".old"
	if err := os.WriteFile(n, b, 0o755); err != nil {
		return err
	}
	os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		os.Remove(n)
		return err
	}
	if err := os.Rename(n, exe); err != nil {
		os.Rename(old, exe)
		return err
	}
	return nil
}
