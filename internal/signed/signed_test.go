package signed

import (
	"bytes"
	"crypto/ed25519"
	"os"
	"path/filepath"
	"testing"
)

func TestRelease(t *testing.T) {
	pub, k, _ := ed25519.GenerateKey(nil)
	d := t.TempDir()
	exe := filepath.Join(d, "hophome")
	os.WriteFile(exe, []byte("新版"), 0o755)
	b, err := Dir(k, "v1.10.0", d)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Open(pub, b)
	if err != nil || r.Check("hophome", []byte("新版")) != nil {
		t.Fatal(err)
	}
	if r.Check("hophome", []byte("假的")) == nil || r.Check("别的", []byte("新版")) == nil {
		t.Fatal("内容不对也通过了")
	}
	other, _, _ := ed25519.GenerateKey(nil)
	if _, err := Open(other, b); err == nil {
		t.Fatal("别人签的也认了")
	}
	if _, err := Open(nil, b); err == nil {
		t.Fatal("没有公钥时也认了")
	}
	for i, c := range b { // 改清单里任何一处内容
		if c != 'A' {
			continue
		}
		x := bytes.Clone(b)
		x[i] = 'Q' // 换成 B 只动最低一位，在 base64 结尾处可能是没用到的位
		if _, err := Open(pub, x); err == nil {
			t.Fatal("改过的清单也认了")
		}
	}
	for v, want := range map[string]bool{"v1.9.9": true, "v1.10.0": false, "v1.10.1": false, "v2.0.0": false, "dev": true, "v0.99.99": true} {
		if r.Newer(v) != want {
			t.Fatalf("从 %s 更新到 v1.10.0 应为 %v", v, want)
		}
	}
	if err := Replace(exe, []byte("换过")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "换过" {
		t.Fatal(string(b))
	}
}
