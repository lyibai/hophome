// Package e2e 两台设备之间的端到端加密。
//
// 握手用 Noise 协议（IK，X25519 + AES-256-GCM + SHA-256）：发起方事先从二维码里拿到对方的公钥，
// 自己的公钥加密后发出，中继看不到。首次配对再混入二维码里的一次性口令（IKpsk2）。
// 握手完成后每个方向派生两把密钥，一把给按顺序送达的数据，一把给线路探测和确认；
// 每帧带明文序号作随机数，所以换线、补发都不影响解密，改动一个字节就解不开。
package e2e

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"

	"github.com/flynn/noise"
)

const (
	Connect = 1 // 已配对的设备来连接
	Pair    = 2 // 首次配对

	Data = 0x01 // 按序号去重、排序、补发
	Ctl  = 0x02 // 探测、确认，丢了不补

	Hello = 0x10 // [0x10][模式] + 握手第一条
	Reply = 0x11 // [0x11] + 握手第二条

	head   = 9
	maxSeq = 1 << 40 // 远低于 AES-GCM 同一把密钥的安全上限
)

var (
	ErrAuth = errors.New("数据被改动过，或不是对方发来的")
	suite   = noise.NewCipherSuite(noise.DH25519, noise.CipherAESGCM, noise.HashSHA256)
)

// Key 设备的长期密钥，只存在自己的设备上
type Key = noise.DHKey

func NewKey() (Key, error) { return suite.GenerateKeypair(rand.Reader) }

func config(mode byte, psk []byte) noise.Config {
	c := noise.Config{CipherSuite: suite, Random: rand.Reader, Pattern: noise.HandshakeIK, Prologue: []byte{'h', 'o', 'p', 'h', 'o', 'm', 'e', '/', '1', '|', mode}}
	if mode == Pair {
		c.PresharedKey, c.PresharedKeyPlacement = psk, 2
	}
	return c
}

// Initiator 发起方，Finish 收到回复后得到加密通道
type Initiator struct{ hs *noise.HandshakeState }

// Start 生成第一条握手消息。psk 只在配对时使用，32 字节
func Start(mode byte, me Key, peer, psk, payload []byte) (*Initiator, []byte, error) {
	c := config(mode, psk)
	c.Initiator, c.StaticKeypair, c.PeerStatic = true, me, peer
	hs, err := noise.NewHandshakeState(c)
	if err != nil {
		return nil, nil, err
	}
	m, _, _, err := hs.WriteMessage([]byte{Hello, mode}, payload)
	return &Initiator{hs}, m, err
}

func (i *Initiator) Finish(m []byte) (*Crypt, []byte, error) {
	if len(m) < 1 || m[0] != Reply {
		return nil, nil, ErrAuth
	}
	p, a, b, err := i.hs.ReadMessage(nil, m[1:])
	if err != nil || a == nil {
		return nil, nil, ErrAuth
	}
	c, err := newCrypt(a, b)
	return c, p, err
}

// Request 收到的第一条握手消息。这时还不能相信对方在线：第一条消息可以被人录下来重放，
// 要等收到用新密钥加密的一帧才算数
type Request struct {
	Mode    byte
	Peer    []byte // 对方的长期公钥
	Payload []byte
	hs      *noise.HandshakeState
}

func Accept(me Key, m, psk []byte) (*Request, error) {
	if len(m) < 2 || m[0] != Hello || (m[1] != Connect && m[1] != Pair) || (m[1] == Pair && len(psk) != 32) {
		return nil, ErrAuth
	}
	c := config(m[1], psk)
	c.StaticKeypair = me
	hs, err := noise.NewHandshakeState(c)
	if err != nil {
		return nil, err
	}
	p, _, _, err := hs.ReadMessage(nil, m[2:])
	if err != nil {
		return nil, ErrAuth
	}
	return &Request{m[1], hs.PeerStatic(), p, hs}, nil
}

func (r *Request) Reply(payload []byte) (*Crypt, []byte, error) {
	m, a, b, err := r.hs.WriteMessage([]byte{Reply}, payload)
	if err != nil {
		return nil, nil, err
	}
	c, err := newCrypt(b, a)
	return c, m, err
}

// Crypt 握手后的加密通道。Seal 不能并发调用
type Crypt struct {
	out, in [2]cipher.AEAD
	seq     [2]uint64
}

func newCrypt(out, in *noise.CipherState) (*Crypt, error) {
	c := &Crypt{}
	for i, name := range []string{"hophome data", "hophome ctl"} {
		for j, cs := range []*noise.CipherState{out, in} {
			root := cs.UnsafeKey()
			k, err := hkdf.Expand(sha256.New, root[:], name, 32)
			if err != nil {
				return nil, err
			}
			b, err := aes.NewCipher(k)
			if err != nil {
				return nil, err
			}
			a, err := cipher.NewGCM(b)
			if err != nil {
				return nil, err
			}
			if j == 0 {
				c.out[i] = a
			} else {
				c.in[i] = a
			}
		}
	}
	return c, nil
}

func nonce(seq uint64) []byte { return binary.BigEndian.AppendUint64(make([]byte, 4, 12), seq) }

// Seal 加密一帧，返回序号和可以直接发出的内容
func (c *Crypt) Seal(kind byte, p []byte) (uint64, []byte, error) {
	i := kind - 1
	n := c.seq[i]
	if n >= maxSeq {
		return 0, nil, errors.New("会话太长，请重新连接")
	}
	c.seq[i]++
	b := make([]byte, head, head+len(p)+16)
	b[0] = kind
	binary.BigEndian.PutUint64(b[1:], n)
	return n, c.out[i].Seal(b, nonce(n), p, b[:head]), nil
}

// Open 解密一帧。是否重复由调用方按序号判断
func (c *Crypt) Open(b []byte) (kind byte, seq uint64, p []byte, err error) {
	if len(b) < head+16 || (b[0] != Data && b[0] != Ctl) {
		return 0, 0, nil, ErrAuth
	}
	kind, seq = b[0], binary.BigEndian.Uint64(b[1:])
	if seq >= maxSeq {
		return 0, 0, nil, ErrAuth
	}
	if p, err = c.in[kind-1].Open(nil, nonce(seq), b[head:], b[:head]); err != nil {
		return 0, 0, nil, ErrAuth
	}
	return
}
