package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	awgtun "github.com/amnezia-vpn/amneziawg-go/v3/tun"
	"github.com/miekg/dns"
	"github.com/xtls/xray-core/common/buf"
	xnet "github.com/xtls/xray-core/common/net"
	xtun "github.com/xtls/xray-core/proxy/tun"
	"yolovpn/core"
)

// wire is one end of a cable between two stacks.
type wire struct {
	in, out chan []byte
	done    chan struct{}
	once    *sync.Once
	events  chan awgtun.Event
}

func cable() (*wire, *wire) {
	a, b := make(chan []byte, 4096), make(chan []byte, 4096)
	done, once := make(chan struct{}), new(sync.Once)
	ev := make(chan awgtun.Event, 1)
	ev <- awgtun.EventUp
	return &wire{a, b, done, once, ev}, &wire{b, a, done, once, ev}
}
func (w *wire) Start() error          { return nil }
func (w *wire) Close() error          { w.once.Do(func() { close(w.done) }); return nil }
func (w *wire) Name() (string, error) { return "wire", nil }
func (w *wire) Index() (int, error)   { return 0, nil }
func (w *wire) ReadPacket(b []byte) ([]byte, error) {
	select {
	case p := <-w.in:
		return b[:copy(b, p)], nil
	case <-w.done:
		return nil, os.ErrClosed
	}
}
func (w *wire) WritePacket(h, p []byte) error {
	select {
	case w.out <- append(append(make([]byte, 0, len(h)+len(p)), h...), p...):
		return nil
	case <-w.done:
		return os.ErrClosed
	}
}

// awgWire is the same for the device.
type awgWire struct{ *wire }

func (w awgWire) File() *os.File { return nil }
func (w awgWire) Read(b [][]byte, n []int, off int) (int, error) {
	p, err := w.ReadPacket(b[0][off:])
	n[0] = len(p)
	return 1, err
}
func (w awgWire) Write(b [][]byte, off int) (int, error) {
	for _, p := range b {
		if err := w.WritePacket(p[off:], nil); err != nil {
			return 0, err
		}
	}
	return len(b), nil
}
func (w awgWire) MTU() (int, error)           { return 1280, nil }
func (w awgWire) Events() <-chan awgtun.Event { return w.events }
func (w awgWire) BatchSize() int              { return 1 }

// internet is what the servers of the tests lead to: DNS on 53, a greeting with the name on 80, an echo elsewhere.
type internet struct {
	name    string
	queries atomic.Int32
}

func (n *internet) HandleConnection(c net.Conn, d xnet.Destination) {
	defer c.Close()
	if d.Network == xnet.Network_UDP {
		if d.Port == 53000 {
			for {
				mb, err := c.(buf.Reader).ReadMultiBuffer()
				if err != nil {
					return
				}
				_ = c.(buf.Writer).WriteMultiBuffer(mb)
			}
		}
		// packets of an outer tunnel: hand them to the real port
		n.forward(c, d)
		return
	}
	switch d.Port {
	case 53:
		for {
			var l [2]byte
			if _, err := io.ReadFull(c, l[:]); err != nil {
				return
			}
			b := make([]byte, binary.BigEndian.Uint16(l[:]))
			if _, err := io.ReadFull(c, b); err != nil {
				return
			}
			q := new(dns.Msg)
			if q.Unpack(b) != nil {
				return
			}
			m := new(dns.Msg)
			m.SetReply(q)
			if q.Question[0].Qtype == dns.TypeA {
				n.queries.Add(1)
				rr, _ := dns.NewRR(q.Question[0].Name + " 60 IN A 203.0.113.7")
				m.Answer = append(m.Answer, rr)
			}
			b, _ = m.Pack()
			_, _ = c.Write(append([]byte{byte(len(b) >> 8), byte(len(b))}, b...))
		}
	case 80:
		_, _ = c.Write([]byte(n.name))
	case 81:
		chunk := make([]byte, 64<<10)
		for {
			if _, err := c.Write(chunk); err != nil {
				return
			}
		}
	default:
		_, _ = io.Copy(c, c)
	}
}

func (n *internet) forward(c net.Conn, d xnet.Destination) {
	out, err := net.Dial("udp4", "127.0.0.1:"+d.Port.String())
	if err != nil {
		return
	}
	defer out.Close()
	go func() {
		b := make([]byte, 2048)
		for {
			k, err := out.Read(b)
			if err != nil {
				return
			}
			_, _ = c.Write(b[:k])
		}
	}()
	b := make([]byte, 2048)
	for {
		k, err := c.Read(b)
		if err != nil {
			return
		}
		_, _ = out.Write(b[:k])
	}
}

func freePort(t testing.TB) int {
	l, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.LocalAddr().(*net.UDPAddr).Port
}

type testServer struct {
	*internet
	client core.Server
	stop   func()
}

func startServer(t testing.TB, name string) *testServer {
	c, err := NewConfig(name, "127.0.0.1", freePort(t))
	if err != nil {
		t.Fatal(err)
	}
	k, err := c.AddClient("phone")
	if err != nil {
		t.Fatal(err)
	}
	a, b := cable()
	n := &internet{name: name}
	s, err := xtun.NewStack(context.Background(), xtun.StackOptions{Tun: b, MTU: 1280, IdleTimeout: time.Minute, Remote: true}, n)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Start()
	d, err := c.Device(awgWire{a})
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	stop := func() { once.Do(func() { d.Close(); _ = s.Close() }) }
	t.Cleanup(stop)
	return &testServer{n, *k, stop}
}

// phone gives every connection the app that the destination's last byte names.
type phone struct{}

func (phone) OwnerUID(_ int, _, dst netip.AddrPort) int { b := dst.Addr().As4(); return int(b[3]) }
func (phone) Changed()                                  {}

func startEngine(t testing.TB, c *core.Config) (*core.Engine, xtun.Stack) {
	a, b := cable()
	e, err := core.New(a, c, phone{})
	if err != nil {
		t.Fatal(err)
	}
	s, err := xtun.NewStack(context.Background(), xtun.StackOptions{Tun: b, MTU: core.TunMTU, IdleTimeout: time.Minute,
		Addresses: []netip.Addr{netip.MustParseAddr("10.77.0.1")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Start()
	t.Cleanup(func() { e.Stop(); _ = s.Close() })
	return e, s
}

func get(t testing.TB, s xtun.Stack, addr string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	c, err := s.DialTCP(ctx, netip.MustParseAddrPort(addr))
	if err != nil {
		return "err: " + err.Error()
	}
	defer c.Close()
	done := make(chan string, 1)
	go func() { b, _ := io.ReadAll(c); done <- string(b) }()
	select {
	case b := <-done:
		return b
	case <-ctx.Done():
		return "err: timeout"
	}
}

func plainDNS(c *core.Config) *core.Config {
	c.DNS = core.DNSConfig{Address: "9.9.9.9"}
	return c
}

func TestRooms(t *testing.T) {
	t.Parallel()
	a, b, far := startServer(t, "alpha"), startServer(t, "beta"), startServer(t, "far")
	// only the internet behind alpha knows the way to this address
	awg := far.client.Links[0].AWG
	awg.Endpoint = strings.Replace(awg.Endpoint, "127.0.0.1", "192.0.2.2", 1)
	e, s := startEngine(t, plainDNS(&core.Config{
		Servers: []core.Server{a.client, b.client, far.client},
		Rooms: []core.Room{{ID: "fast", Kind: core.RoomVPN, Servers: []string{a.client.ID}}, {ID: "work", Kind: core.RoomVPN, Servers: []string{b.client.ID}},
			{ID: "deaf", Kind: core.RoomBlock}, {ID: "quiet", Kind: core.RoomChain, Entry: a.client.ID, Exit: far.client.ID}},
		Apps: map[string]string{"2": "work", "3": "deaf", "4": "quiet"}, Default: "fast",
	}))
	// every app at the same time, each through its own room
	var wg sync.WaitGroup
	for addr, want := range map[string]string{"198.51.100.1:80": "alpha", "198.51.100.2:80": "beta", "198.51.100.3:80": "", "198.51.100.4:80": "far"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := get(t, s, addr); got != want {
				t.Errorf("%s: got %q, want %q; %s", addr, got, want, e.State())
			}
		}()
	}
	wg.Wait()
	// a private address is not on the other side
	if got := get(t, s, "192.168.1.1:80"); got != "" {
		t.Errorf("private: %q", got)
	}
	var flows []core.Flow
	_ = json.Unmarshal([]byte(e.Flows()), &flows)
	blocked := 0
	for _, f := range flows {
		if f.Blocked && f.UID == 3 {
			blocked++
		}
	}
	if blocked != 1 {
		t.Errorf("flows: %+v", flows)
	}
}

func ask(t testing.TB, s xtun.Stack, name string, kind uint16) *dns.Msg {
	u, err := s.DialUDP()
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	q := new(dns.Msg)
	q.SetQuestion(name, kind)
	b, _ := q.Pack()
	_, _ = u.WriteTo(b, net.UDPAddrFromAddrPort(netip.MustParseAddrPort("10.77.0.2:53")))
	got := make(chan *dns.Msg, 1)
	go func() {
		p := make([]byte, 2048)
		n, _, err := u.ReadFrom(p)
		m := new(dns.Msg)
		if err == nil && m.Unpack(p[:n]) == nil {
			got <- m
		}
	}()
	select {
	case m := <-got:
		return m
	case <-time.After(12 * time.Second):
		t.Fatal("no answer for ", name)
		return nil
	}
}

func TestDNSAndFilter(t *testing.T) {
	t.Parallel()
	a := startServer(t, "alpha")
	e, s := startEngine(t, plainDNS(&core.Config{Servers: []core.Server{a.client}, Rooms: []core.Room{{ID: "fast", Kind: core.RoomVPN}},
		Default: "fast", Trackers: true, Block: []string{"bad.example"}, Allow: []string{"good.bad.example"}}))
	for name, want := range map[string]int{"site.example.": 1, "x.bad.example.": 0, "good.bad.example.": 1, "mc.yandex.ru.": 0, "yandex.ru.": 1} {
		if m := ask(t, s, name, dns.TypeA); len(m.Answer) != want {
			t.Errorf("%s: %v", name, m)
		}
	}
	if m := ask(t, s, "site.example.", dns.TypeAAAA); len(m.Answer) != 0 || m.Rcode != dns.RcodeSuccess {
		t.Errorf("AAAA: %v", m)
	}
	before := a.queries.Load()
	ask(t, s, "site.example.", dns.TypeA)
	if a.queries.Load() != before {
		t.Error("not cached")
	}
	// the address is known by its name now
	if got := get(t, s, "203.0.113.7:80"); got != "alpha" {
		t.Error(got)
	}
	if !strings.Contains(e.Flows(), ".example\"") {
		t.Error(e.Flows())
	}
}

func TestUDP(t *testing.T) {
	t.Parallel()
	a := startServer(t, "alpha")
	_, s := startEngine(t, plainDNS(&core.Config{Servers: []core.Server{a.client}, Rooms: []core.Room{{ID: "fast", Kind: core.RoomVPN}}, Default: "fast"}))
	u, _ := s.DialUDP()
	defer u.Close()
	for _, size := range []int{10, 1200, 4000} {
		want := bytes.Repeat([]byte{7}, size)
		_, _ = u.WriteTo(want, net.UDPAddrFromAddrPort(netip.MustParseAddrPort("198.51.100.1:53000")))
		p := make([]byte, 9000)
		got := make(chan int, 1)
		go func() { n, _, _ := u.ReadFrom(p); got <- n }()
		select {
		case n := <-got:
			if !bytes.Equal(p[:n], want) {
				t.Errorf("%d bytes came back as %d", size, n)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("no echo of ", size)
		}
	}
}

func TestUpdateKeepsConnections(t *testing.T) {
	t.Parallel()
	a := startServer(t, "alpha")
	c := core.Config{Servers: []core.Server{a.client}, Rooms: []core.Room{{ID: "fast", Kind: core.RoomVPN}}, Default: "fast"}
	plainDNS(&c)
	e, s := startEngine(t, &c)
	conn, err := s.DialTCP(context.Background(), netip.MustParseAddrPort("198.51.100.1:7"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	echo := func() {
		t.Helper()
		_, _ = conn.Write([]byte("ping"))
		b := make([]byte, 4)
		done := make(chan error, 1)
		go func() { _, err := io.ReadFull(conn, b); done <- err }()
		select {
		case err := <-done:
			if err != nil || string(b) != "ping" {
				t.Fatal(err, b)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("no echo")
		}
	}
	echo()
	c2 := c
	c2.Block = []string{"x.example"}
	e.Update(&c2)
	echo()
	e.NetworkChanged()
	echo()
}

// When the only way stops, nothing goes past the tunnel, and another server takes over.
func TestFailover(t *testing.T) {
	t.Parallel()
	a, b := startServer(t, "alpha"), startServer(t, "beta")
	e, s := startEngine(t, plainDNS(&core.Config{Servers: []core.Server{a.client, b.client}, Rooms: []core.Room{{ID: "fast", Kind: core.RoomVPN}}, Default: "fast"}))
	first := get(t, s, "198.51.100.1:80")
	first2 := map[string]*testServer{"alpha": a, "beta": b}[first]
	if first2 == nil {
		t.Fatal(first)
	}
	first2.stop()
	start := time.Now()
	for time.Since(start) < 40*time.Second {
		if got := get(t, s, "198.51.100.1:80"); got != first && !strings.HasPrefix(got, "err") && got != "" {
			t.Logf("moved from %s to %s in %v", first, got, time.Since(start).Round(100*time.Millisecond))
			return
		}
	}
	t.Fatal(e.State())
}

func TestSpeed(t *testing.T) {
	a := startServer(t, "alpha")
	_, s := startEngine(t, plainDNS(&core.Config{Servers: []core.Server{a.client}, Rooms: []core.Room{{ID: "fast", Kind: core.RoomVPN}}, Default: "fast"}))
	c, err := s.DialTCP(context.Background(), netip.MustParseAddrPort("198.51.100.1:81"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	time.AfterFunc(4*time.Second, func() { c.Close() })
	start := time.Now()
	n, _ := io.Copy(io.Discard, c)
	speed := float64(n) * 8 / time.Since(start).Seconds() / 1e6
	t.Logf("%.0f Mbit/s", speed)
	if speed < 100 {
		t.Error("too slow")
	}
}

// The same through Reality, to the real internet: the target and the resolver are outside.
func TestReality(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the internet")
	}
	t.Parallel()
	c, _ := NewConfig("reality", "127.0.0.1", 1)
	l, _ := net.Listen("tcp4", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	if err := c.AddReality("127.0.0.1", port, "www.cloudflare.com:443", "www.cloudflare.com"); err != nil {
		t.Fatal(err)
	}
	k, err := c.AddClient("phone")
	if err != nil {
		t.Fatal(err)
	}
	x, err := c.Xray(Private)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	k.Links = k.Links[1:]
	start := time.Now()
	e, s := startEngine(t, &core.Config{Servers: []core.Server{*k}, Rooms: []core.Room{{ID: "fast", Kind: core.RoomVPN}}, Default: "fast",
		DNS: core.DNSConfig{Address: "9.9.9.9", Name: "dns.quad9.net"}})
	for range 100 {
		if strings.Contains(e.State(), `"on"`) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Log("connected", time.Since(start))
	if m := ask(t, s, "one.one.one.one.", dns.TypeA); len(m.Answer) == 0 {
		t.Fatal(m, e.State())
	}
	t.Log("answered", time.Since(start), e.State())
}
