package core

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/netip"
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
	for prefer, want := range map[string]string{"": "awg xray cdn sni hy2 ss wg", "fast": "awg xray hy2 ss wg",
		"cdn": "awg xray cdn sni hy2 ss wg", "sni": "sni", "wg": "wg", "awg": "awg", "call": ""} {
		if got := names(allowed(candidatesOf(c, nil, ""), prefer)); got != want {
			t.Errorf("%s: %s", prefer, got)
		}
	}
}

func TestBetter(t *testing.T) {
	s := allWays()
	cs := []candidate{{s, 0}, {s, 2}, {s, 3}}
	g := newGroup("x", &Config{}, &memory{}, cs, nil, func() {})
	if names(g.better(cs[0])) != "cdn" || names(g.better(cs[2])) != "cdn" || len(g.better(cs[1])) != 0 {
		t.Error("nothing is better than the CDN")
	}
	// a server without a CDN
	g = newGroup("x", &Config{}, &memory{}, []candidate{cs[0], cs[2]}, nil, func() {})
	if names(g.better(cs[2])) != "awg" || len(g.better(cs[0])) != 0 {
		t.Error("the usual ways are better than another bridge")
	}
}

// fakeLink answers questions about names.
type fakeLink struct{}

func (fakeLink) DialTCP(context.Context, netip.AddrPort) (net.Conn, error) {
	a, b := net.Pipe()
	go func() {
		for {
			q, err := readFrame(b)
			m := new(dns.Msg)
			if err != nil || m.Unpack(q) != nil {
				return
			}
			o, _ := new(dns.Msg).SetReply(m).Pack()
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

// The CDN is what everybody starts with. When it does not answer another way is taken.
func TestCDNFirst(t *testing.T) {
	t.Parallel()
	s := allWays()
	cs := []candidate{{s, 0}, {s, 1}, {s, 2}, {s, 3}}
	settles(t, run(t, &memory{}, WayCDN, cs, func(candidate) (Link, error) { return fakeLink{}, nil }), "cdn", time.Second)
	settles(t, run(t, &memory{}, WayCDN, cs, func(c candidate) (Link, error) {
		if c.way() == "cdn" {
			return nil, errNoRoute
		}
		return fakeLink{}, nil
	}), "sni", 4*time.Second)
	settles(t, run(t, &memory{}, WayCDN, []candidate{cs[0], cs[2], cs[3]}, func(c candidate) (Link, error) {
		if c.kind() == "bridge" {
			return nil, errNoRoute
		}
		return fakeLink{}, nil
	}), "awg", 7*time.Second)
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

// The private key stays the same and does not leave the phone.
func TestJoined(t *testing.T) {
	s := &Server{ID: "door", Token: "x"}
	var asked []string
	ask := func(q string) string {
		asked = append(asked, q)
		return `{"bridges":[{"kind":"awg","awg":{"addresses":["10.77.1.1/32"]}},{"kind":"wg","awg":{}}]}`
	}
	out, err := joined(s, ask)
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Bridges []LinkConf }
	_ = json.Unmarshal([]byte(out), &got)
	key := got.Bridges[0].AWG.PrivateKey
	if len(key) != 44 || got.Bridges[1].AWG.PrivateKey != "" || strings.Contains(asked[0], key) {
		t.Fatal("wrong keys")
	}
	s.Links = got.Bridges
	if again, _ := joined(s, ask); again != out || asked[0] != asked[1] {
		t.Error("another key")
	}
	if _, err := joined(s, func(string) string { return `{"error":"это может только владелец"}` }); err == nil {
		t.Error("an older server has no keys")
	}
}
