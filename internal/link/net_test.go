package link

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeRouter 一台假的家用路由器，会应答 UPnP
func fakeRouter(t *testing.T, ext string) *[]string {
	t.Helper()
	var mu sync.Mutex
	calls := &[]string{}
	const st = "urn:schemas-upnp-org:service:WANIPConnection:1"
	var s *httptest.Server
	s = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path == "/d.xml" {
			fmt.Fprintf(w, `<?xml version="1.0"?><root xmlns="urn:schemas-upnp-org:device-1-0"><specVersion><major>1</major><minor>0</minor></specVersion><device><deviceType>urn:schemas-upnp-org:device:InternetGatewayDevice:1</deviceType><UDN>uuid:x</UDN><serviceList><service><serviceType>%s</serviceType><serviceId>a</serviceId><controlURL>/c</controlURL><eventSubURL>/e</eventSubURL><SCPDURL>/s</SCPDURL></service></serviceList></device></root>`, st)
			return
		}
		b, _ := io.ReadAll(q.Body)
		a := strings.Trim(q.Header.Get("SOAPAction"), `"`)
		a = a[strings.Index(a, "#")+1:]
		mu.Lock()
		*calls = append(*calls, a+" "+string(b))
		mu.Unlock()
		x := ""
		if a == "GetExternalIPAddress" {
			x = "<NewExternalIPAddress>" + ext + "</NewExternalIPAddress>"
		}
		w.Header().Set("Content-Type", "text/xml")
		fmt.Fprintf(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:%sResponse xmlns:u="%s">%s</u:%sResponse></s:Body></s:Envelope>`, a, st, x, a)
	}))
	t.Cleanup(s.Close)
	c, err := net.ListenMulticastUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 1900})
	if err != nil {
		t.Skip("这里不能收组播：", err)
	}
	t.Cleanup(func() { c.Close() })
	x, err := net.Dial("udp4", "239.255.255.250:1900") // 有些系统和虚拟机不让发组播，或发到了别的网卡上
	if err != nil {
		t.Skip("这里不能发组播：", err)
	}
	defer x.Close()
	x.Write([]byte("probe"))
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	for b := make([]byte, 2000); ; {
		n, _, err := c.ReadFromUDP(b)
		if err != nil {
			t.Skip("自己发的组播自己收不到：", err)
		}
		if string(b[:n]) == "probe" {
			break
		}
	}
	c.SetReadDeadline(time.Time{})
	go func() {
		b := make([]byte, 2000)
		for {
			n, from, err := c.ReadFromUDP(b)
			if err != nil {
				return
			}
			if strings.Contains(string(b[:n]), st) {
				c.WriteToUDP([]byte("HTTP/1.1 200 OK\r\nST: "+st+"\r\nUSN: uuid:x::"+st+"\r\nLOCATION: "+s.URL+"/d.xml\r\n\r\n"), from)
			}
		}
	}()
	return calls
}

func freePort(t *testing.T) int {
	c, err := net.ListenPacket("udp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func TestOpenPort(t *testing.T) {
	calls := fakeRouter(t, "203.0.113.9")
	p := freePort(t)
	n, err := OpenPort(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(*calls, "\n")
	if !strings.Contains(all, fmt.Sprintf("<NewExternalPort>%d<", p)) || !strings.Contains(all, "<NewProtocol>UDP<") || strings.Contains(all, "<NewLeaseDuration>0<") {
		t.Fatal(all)
	}
	pc, err := n.newPC(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	pc.CreateDataChannel("x", nil)
	o, _ := pc.CreateOffer(nil)
	sdp, err := n.gather(t.Context(), pc, o)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sdp, fmt.Sprintf("203.0.113.9 %d typ srflx", p)) {
		t.Fatal("对方看不到打开的端口：\n" + sdp)
	}
	n.Close()
	if !strings.Contains(strings.Join(*calls, "\n"), "DeletePortMapping ") {
		t.Fatal("退出时没有关掉端口")
	}
}

func TestOpenPortBehindCarrier(t *testing.T) {
	fakeRouter(t, "100.70.1.2")
	n, err := OpenPort(t.Context(), freePort(t))
	if err == nil || n == nil {
		t.Fatal("多户共用地址时应当说明开端口没有用，并继续用普通方式：", err)
	}
	n.Close()
}
