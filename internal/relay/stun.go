package relay

import (
	"context"
	"net"

	"github.com/pion/stun/v4"
)

// STUN 只回答「你的公网地址是什么」，不转发任何东西。自带一个，就不用依赖别家的服务器
func STUN(ctx context.Context, addr string) error {
	c, err := net.ListenPacket("udp", addr)
	if err != nil {
		return err
	}
	context.AfterFunc(ctx, func() { c.Close() })
	b := make([]byte, 1500)
	for {
		n, from, err := c.ReadFrom(b)
		if err != nil {
			return err
		}
		u, ok := from.(*net.UDPAddr)
		m := &stun.Message{Raw: append([]byte(nil), b[:n]...)}
		if !ok || !stun.IsMessage(b[:n]) || m.Decode() != nil || m.Type != stun.BindingRequest {
			continue
		}
		r, err := stun.Build(stun.NewTransactionIDSetter(m.TransactionID), stun.BindingSuccess, &stun.XORMappedAddress{IP: u.IP, Port: u.Port}, stun.Fingerprint)
		if err == nil {
			c.WriteTo(r.Raw, from)
		}
	}
}
