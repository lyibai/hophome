package roster

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"
)

func FuzzOpen(f *testing.F) {
	pub, k, _ := ed25519.GenerateKey(nil)
	f.Add([]byte(`{}`), "x")
	f.Add([]byte(`{"relays":[{"url":"https://a.example"}]}`), base64.RawURLEncoding.EncodeToString(make([]byte, 96)))
	f.Fuzz(func(t *testing.T, b []byte, v string) {
		if _, err := Open(pub, b, time.Now()); err == nil {
			t.Fatal("没有签名也收下了")
		}
		if json.Valid(b) { // 签名对、内容乱来
			s, _ := json.Marshal(signed{List: b, Sig: ed25519.Sign(k, append([]byte(tag), b...))})
			Open(pub, s, time.Now())
		}
		Vouched(v, "box")
	})
}
