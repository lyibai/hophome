// Package power 让电脑在远程期间不睡着，也能叫醒同一个网络里睡着的另一台
package power

import (
	"bytes"
	"net"
)

// Macs 这台电脑网卡的地址，叫醒它时要用。虚拟网卡和随机地址叫不醒，不算
func Macs() []string {
	r := []string{}
	is, _ := net.Interfaces()
	for _, i := range is {
		if len(i.HardwareAddr) != 6 || i.HardwareAddr[0]&2 != 0 || i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || len(casts(i)) == 0 {
			continue
		}
		if r = append(r, i.HardwareAddr.String()); len(r) == 4 {
			break
		}
	}
	return r
}

// casts 这块网卡所在各个网络的广播地址
func casts(i net.Interface) (r []net.IP) {
	as, _ := i.Addrs()
	for _, a := range as {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.To4() == nil || !n.IP.IsPrivate() || len(n.Mask) != 4 {
			continue
		}
		b := bytes.Clone(n.IP.To4())
		for k := range b {
			b[k] |= ^n.Mask[k]
		}
		r = append(r, b)
	}
	return
}

// packet 唤醒用的内容：六个 0xff，再把网卡地址重复十六遍
func packet(mac net.HardwareAddr) []byte {
	return append(bytes.Repeat([]byte{0xff}, 6), bytes.Repeat(mac, 16)...)
}

// Wake 在这台电脑所在的网络里发唤醒信号，返回发出了几个。只发到本地网络，内容固定
func Wake(macs []string) (sent int) {
	var to []net.IP
	is, _ := net.Interfaces()
	for _, i := range is {
		if i.Flags&net.FlagUp != 0 && i.Flags&net.FlagBroadcast != 0 {
			to = append(to, casts(i)...)
		}
	}
	return wake(macs, to, 9)
}

func wake(macs []string, to []net.IP, port int) (sent int) {
	c, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return
	}
	defer c.Close()
	for _, s := range macs[:min(len(macs), 4)] {
		m, err := net.ParseMAC(s)
		if err != nil || len(m) != 6 {
			continue
		}
		for _, ip := range to {
			if _, err := c.WriteToUDP(packet(m), &net.UDPAddr{IP: ip, Port: port}); err == nil {
				sent++
			}
		}
	}
	return
}
