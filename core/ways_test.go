package core

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func allWays() *Server {
	return &Server{ID: "a", Links: []LinkConf{{Kind: "awg", AWG: &AWGConf{Params: map[string]string{"jc": "4"}}}, {Kind: "xray"},
		{Kind: "bridge", Xray: json.RawMessage(`{"streamSettings":{"xhttpSettings":{}}}`)},
		{Kind: "bridge", Xray: json.RawMessage(`{"streamSettings":{"realitySettings":{}}}`)}, {Kind: "hy2"}, {Kind: "ss"}, {Kind: "wg", AWG: &AWGConf{}}}}
}

func names(cs []candidate) string {
	var l []string
	for _, c := range cs {
		l = append(l, c.way())
	}
	return strings.Join(l, " ")
}

func TestAllowed(t *testing.T) {
	c := &Config{Servers: []Server{*allWays()}}
	for prefer, want := range map[string]string{"": "awg xray cdn sni hy2 ss wg", "smart": "awg xray cdn sni hy2 ss wg", "fast": "awg xray hy2 ss wg",
		"cdn": "cdn", "sni": "sni", "wg": "wg", "awg": "awg", "call": ""} {
		if got := names(allowed(candidatesOf(c, nil, ""), prefer)); got != want {
			t.Errorf("%s: %s", prefer, got)
		}
	}
}

func TestBetter(t *testing.T) {
	s := allWays()
	cs := []candidate{{s, 0}, {s, 2}, {s, 3}}
	g := newGroup("x", &Config{}, &memory{}, cs, nil, func() {})
	if got := names(g.better(cs[1])); got != "awg" {
		t.Error("the usual ways are better than a bridge:", got)
	}
	if len(g.better(cs[0])) != 0 {
		t.Error("a bridge is not better")
	}
}

// fakeLink answers questions about names, and says nothing more on a connection after some bytes.
type fakeLink struct{ freeze int }

func (f fakeLink) DialTCP(context.Context, netip.AddrPort) (net.Conn, error) {
	a, b := net.Pipe()
	in := make(chan []byte, 1000)
	go func() {
		defer close(in)
		for {
			q, err := readFrame(b)
			if err != nil {
				return
			}
			in <- q
		}
	}()
	go func() {
		sent := 0
		for q := range in {
			m := new(dns.Msg)
			if m.Unpack(q) != nil {
				return
			}
			r := new(dns.Msg)
			r.SetReply(m)
			if m.Question[0].Qtype == dns.TypeDNSKEY {
				rr, _ := dns.NewRR(`. 60 IN TXT "` + strings.Repeat("x", 250) + `" "` + strings.Repeat("y", 250) + `"`)
				r.Answer = append(r.Answer, rr)
			}
			o, _ := r.Pack()
			if sent += len(o); f.freeze > 0 && sent > f.freeze {
				continue
			}
			_, _ = b.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(o))), o...))
		}
	}()
	return a, nil
}
func (fakeLink) DialUDP(context.Context) (net.PacketConn, error) { return nil, io.EOF }
func (fakeLink) Rebind()                                         {}
func (fakeLink) Close()                                          {}

func run(t *testing.T, m *memory, prefer string, cs []candidate, open func(candidate) (Link, error)) *group {
	g := newGroup("x", &Config{Prefer: prefer, DNS: DNSConfig{Address: "192.0.2.1"}}, m, cs, func(c candidate, _ int) (Link, error) { return open(c) }, func() {})
	g.silence = 300 * time.Millisecond
	g.start()
	t.Cleanup(g.cancel)
	return g
}

func settles(t *testing.T, g *group, way string, limit time.Duration) time.Duration {
	t.Helper()
	start := time.Now()
	for time.Since(start) < limit {
		if a := g.cur.Load(); a != nil && a.way() == way {
			return time.Since(start)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("not on", way, "but", g.state().Kind, g.state().Error)
	return 0
}

// A way that lets the probe through and freezes on a page is left for one that does not, and is not taken again here.
func TestFrozenWay(t *testing.T) {
	t.Parallel()
	s := allWays()
	cs := []candidate{{s, 1}, {s, 2}}
	open := func(c candidate) (Link, error) {
		if c.way() == "xray" {
			return fakeLink{16 << 10}, nil
		}
		return fakeLink{}, nil
	}
	m := &memory{net: "home", lessons: map[string]map[string]Lesson{}}
	g := run(t, m, WaySmart, cs, open)
	settles(t, g, "xray", 2*time.Second)
	settles(t, g, "cdn", 8*time.Second)
	if names(g.usable()) != "cdn" || len(g.better(cs[1])) != 0 {
		t.Error("the frozen way is still taken")
	}
	// who picked the way by hand keeps it
	h := run(t, &memory{}, "xray", cs[:1], open)
	settles(t, h, "xray", 2*time.Second)
	time.Sleep(time.Second)
	settles(t, h, "xray", time.Second)
	// one that is alright stays
	k := run(t, &memory{}, WaySmart, cs, func(candidate) (Link, error) { return fakeLink{}, nil })
	settles(t, k, "xray", 2*time.Second)
	time.Sleep(time.Second)
	settles(t, k, "xray", time.Second)
}

// Where only a bridge works it is found, and the next time it does not have to wait for the others.
func TestSmartLearnsBridge(t *testing.T) {
	t.Parallel()
	s := allWays()
	cs := []candidate{{s, 0}, {s, 1}, {s, 2}}
	closed := func(c candidate) (Link, error) {
		if c.kind() != "bridge" {
			return nil, errNoRoute
		}
		return fakeLink{}, nil
	}
	m := &memory{net: "train", lessons: map[string]map[string]Lesson{}}
	g := run(t, m, WaySmart, cs, closed)
	settles(t, g, "cdn", 6*time.Second)
	g.cancel()
	if d := settles(t, run(t, m, WaySmart, cs, closed), "cdn", 2*time.Second); d > time.Second {
		t.Error("waited", d)
	}
	// at home the same server goes the fast way
	m.net = "home"
	settles(t, run(t, m, WaySmart, cs, func(candidate) (Link, error) { return fakeLink{}, nil }), "awg", 2*time.Second)
}

func TestHysteriaLink(t *testing.T) {
	pin := strings.Repeat("ab", 32)
	s, err := Import("hysteria2://user:pass@192.0.2.1:443?sni=example.com&obfs=salamander&obfs-password=x&insecure=1&pinSHA256=" + pin + "#h")
	if err != nil || s[0].Links[0].Kind != "hy2" || s[0].Name != "h" {
		t.Fatal(s, err)
	}
	if _, err := Import("hy2://a@192.0.2.1:443?insecure=1"); err == nil {
		t.Error("without a check of the certificate")
	}
}

// TestLiveHeavy weighs the ways of a real server. YOLO_LINK is a file with a link.
func TestLiveHeavy(t *testing.T) {
	path := os.Getenv("YOLO_LINK")
	if path == "" {
		t.Skip()
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	l, err := Import(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	for i := range l[0].Links {
		c := candidate{&l[0], i}
		if !c.heavy() {
			continue
		}
		t.Run(c.way(), func(t *testing.T) {
			t.Parallel()
			x, err := openLink(l[0].Links[i])
			if err != nil {
				t.Fatal(err)
			}
			defer x.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			for _, d := range []string{"193.33.167.81", "9.9.9.9", "1.1.1.1"} {
				start := time.Now()
				err := heavy(ctx, x, DNSConfig{Address: d}, 6*time.Second)
				t.Log(d, err, time.Since(start))
				if err != nil {
					t.Error("a good way was taken for a frozen one")
				}
			}
		})
	}
}
