package link

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/huin/goupnp/dcps/internetgateway2"
	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"

	"github.com/lyibai/hophome/internal/say"
)

// Net 怎么对外连接。零值是每次用随机端口；OpenPort 得到的用固定端口，并已请路由器打开
type Net struct {
	once  sync.Once
	api   *webrtc.API
	set   func(*webrtc.SettingEngine)
	open  func(sdp string) string // 把路由器打开的地址也告诉对方
	close func()
}

func (n *Net) make() *webrtc.API {
	n.once.Do(func() {
		var e webrtc.SettingEngine
		e.DetachDataChannels()                 // 自己读写，读得慢时对方会自动放慢
		e.SetSCTPMinCwnd(highWater)            // 不用它自带的减速办法，发多快由 pace 决定
		e.SetSCTPMaxReceiveBufferSize(8 << 20) // 丢了一个包时，后面到的要先放着；放不下，对方就只能一个个地补
		e.SetSCTPFastRtxWnd(64 << 10)
		if n.set != nil {
			n.set(&e)
		}
		n.api = webrtc.NewAPI(webrtc.WithSettingEngine(e))
	})
	return n.api
}

func (n *Net) Close() {
	if n.close != nil {
		n.close()
	}
}

// router 家里的路由器。只请它把一个 UDP 端口转给这台电脑，到时会自动失效
type router interface {
	GetExternalIPAddressCtx(context.Context) (string, error)
	AddPortMappingCtx(ctx context.Context, remote string, ext uint16, proto string, in uint16, client string, on bool, desc string, sec uint32) error
	DeletePortMappingCtx(ctx context.Context, remote string, ext uint16, proto string) error
}

const lease = 2 * time.Hour

func routers(ctx context.Context) (rs []router, locs []*url.URL, err error) {
	a, _, e1 := internetgateway2.NewWANIPConnection2ClientsCtx(ctx)
	for _, c := range a {
		rs, locs = append(rs, c), append(locs, c.Location)
	}
	b, _, e2 := internetgateway2.NewWANIPConnection1ClientsCtx(ctx)
	for _, c := range b {
		rs, locs = append(rs, c), append(locs, c.Location)
	}
	p, _, e3 := internetgateway2.NewWANPPPConnection1ClientsCtx(ctx)
	for _, c := range p {
		rs, locs = append(rs, c), append(locs, c.Location)
	}
	err = errors.Join(e1, e2, e3)
	return
}

// OpenPort 用固定端口，并请路由器打开它。只在用户同意后调用；程序退出时关掉
func OpenPort(ctx context.Context, port int) (*Net, error) {
	mux, err := ice.NewMultiUDPMuxFromPort(port, ice.UDPMuxFromPortWithLoopback())
	if err != nil {
		return nil, err
	}
	n := &Net{close: func() { mux.Close() }}
	n.set = func(e *webrtc.SettingEngine) { e.SetICEUDPMux(mux) }
	c, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	rs, locs, err := routers(c)
	if len(rs) == 0 && err != nil {
		log.Print(err)
	}
	err = errors.New("没有找到支持自动开端口（UPnP）的路由器")
	for i, r := range rs {
		var me, ext string
		if me, err = localTo(locs[i]); err != nil {
			continue
		}
		if ext, err = r.GetExternalIPAddressCtx(c); err != nil {
			continue
		}
		if ip := net.ParseIP(ext); ip == nil || ip.IsPrivate() || shared(ip) {
			err = errors.New(say.F("路由器的外网地址 %s 不是公网地址，运营商让多户共用一个地址，开端口没有用", ext))
			continue
		}
		add := func(c context.Context) error {
			return r.AddPortMappingCtx(c, "", uint16(port), "UDP", uint16(port), me, true, "HopHome", uint32(lease.Seconds()))
		}
		if err = add(c); err != nil {
			continue
		}
		log.Print(say.F("路由器已打开 UDP 端口 %d", port))
		w, end := context.WithCancel(ctx)
		go func() {
			for t := time.NewTicker(lease / 2); ; {
				select {
				case <-w.Done():
					t.Stop()
					return
				case <-t.C:
					add(w)
				}
			}
		}()
		n.open = func(sdp string) string {
			if i := strings.Index(sdp, "a=candidate:"); i >= 0 && strings.Contains(sdp, fmt.Sprintf(" %s %d typ host", me, port)) {
				return sdp[:i] + fmt.Sprintf("a=candidate:7001 1 udp 1694498815 %s %d typ srflx raddr %s rport %d\r\n", ext, port, me, port) + sdp[i:]
			}
			return sdp
		}
		n.close = func() {
			end()
			d, stop := context.WithTimeout(context.Background(), 3*time.Second)
			defer stop()
			r.DeletePortMappingCtx(d, "", uint16(port), "UDP")
			mux.Close()
		}
		return n, nil
	}
	return n, err
}

// shared 运营商级 NAT 专用的地址 100.64.0.0/10
func shared(ip net.IP) bool { v := ip.To4(); return v != nil && v[0] == 100 && v[1]&0xc0 == 64 }

// localTo 和路由器在同一个网里的本机地址
func localTo(u *url.URL) (string, error) {
	p := u.Port()
	if p == "" {
		p = "80"
	}
	if _, err := strconv.Atoi(p); err != nil {
		return "", err
	}
	c, err := net.Dial("udp", net.JoinHostPort(u.Hostname(), p))
	if err != nil {
		return "", err
	}
	defer c.Close()
	h, _, err := net.SplitHostPort(c.LocalAddr().String())
	return h, err
}
