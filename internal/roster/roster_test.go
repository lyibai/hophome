package roster

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func sample(n int) (es []Entry) {
	for i := range n {
		es = append(es, Entry{URL: fmt.Sprintf("https://r%d.example", i), Owner: fmt.Sprint("o", i/2)})
	}
	return
}

func TestSignOpen(t *testing.T) {
	pub, k, _ := ed25519.GenerateKey(nil)
	other, _, _ := ed25519.GenerateKey(nil)
	now := time.Now()
	b, err := Sign(k, List{At: now, Until: now.Add(time.Hour), Relays: sample(3)})
	if err != nil {
		t.Fatal(err)
	}
	if l, err := Open(pub, b, now); err != nil || len(l.Relays) != 3 {
		t.Fatal(err)
	}
	if _, err := Open(other, b, now); err != ErrSig {
		t.Fatal("别人的公钥也核对通过了")
	}
	if _, err := Open(pub, bytes.Replace(b, []byte(`"list": "ey`), []byte(`"list": "fy`), 1), now); err == nil {
		t.Fatal("改过的名单也核对通过了")
	}
	if _, err := Open(pub, b, now.Add(2*time.Hour)); err == nil {
		t.Fatal("过期的名单还能用")
	}
	if _, err := Sign(k, List{At: now, Until: now.Add(time.Hour), Relays: []Entry{{URL: "http://a.example", Owner: "x"}}}); err == nil {
		t.Fatal("不加密的中继不该进名单")
	}
}

func TestFetchKeepsNewest(t *testing.T) {
	pub, k, _ := ed25519.GenerateKey(nil)
	now := time.Now()
	mk := func(age time.Duration, n int) []byte {
		b, _ := Sign(k, List{At: now.Add(-age), Until: now.Add(time.Hour), Relays: sample(n)})
		return b
	}
	serve := func(b *[]byte) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(*b) }))
		t.Cleanup(s.Close)
		return s.URL
	}
	a, b, junk := mk(time.Hour, 1), mk(time.Minute, 2), []byte("坏的")
	src := Source{Name: "x", Key: pub, URLs: []string{serve(&a), serve(&b), serve(&junk)}}
	f := filepath.Join(t.TempDir(), "l")
	if l, err := Fetch(t.Context(), src, f); err != nil || len(l.Relays) != 2 {
		t.Fatal("没有用最新的", err)
	}
	b = a // 有人拿旧名单来充数，或网站都坏了
	if l, err := Fetch(t.Context(), src, f); err != nil || len(l.Relays) != 2 {
		t.Fatal("退回了旧名单", err)
	}
}

func TestByRule(t *testing.T) {
	es := sample(40)
	moved := 0
	for i := range 500 {
		id := fmt.Sprint("pc", i)
		a := ByRule(id, es, 2)
		if len(a) != 2 || a[0].Owner == a[1].Owner {
			t.Fatal("两台应当属于不同的人", a)
		}
		if b := ByRule(id, es[1:], 2); b[0].URL != a[0].URL || b[1].URL != a[1].URL {
			moved++
		}
	}
	if moved > 60 { // 去掉四十分之一，受影响的应当在二十分之一左右
		t.Fatalf("去掉一台中继，500 台电脑里有 %d 台换了地方", moved)
	}
}

func TestVouch(t *testing.T) {
	pub, k, _ := ed25519.GenerateKey(nil)
	v := Vouch(k, "pc1")
	if !bytes.Equal(Vouched(v, "pc1"), pub) || Vouched(v, "pc2") != nil || Vouched("x", "pc1") != nil {
		t.Fatal("凭证核对不对")
	}
}

// 给 test/roster.mjs 核对网页的实现
func TestPrintRule(t *testing.T) {
	if os.Getenv("PRINT_RULE") == "" {
		t.Skip()
	}
	var es []Entry
	for i := range 40 {
		es = append(es, Entry{URL: fmt.Sprintf("https://r%d.example", i), Owner: fmt.Sprintf("o%d", i%9)})
	}
	m := map[string][]string{}
	for i := range 50 {
		box := fmt.Sprintf("box%d", i)
		for _, e := range ByRule(box, es, 4) {
			m[box] = append(m[box], e.URL)
		}
	}
	b, _ := json.Marshal(m)
	fmt.Printf("RULE%s\n", b)
}
