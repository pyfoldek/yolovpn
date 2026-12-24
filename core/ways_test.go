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

// A way that lets the probe through and nothing heavier is left, and not taken again here.
func TestFrozen(t *testing.T) {
	t.Parallel()
	s := allWays()
	cs := []candidate{{s, 0}, {s, 2}, {s, 3}}
	open := func(c candidate) (Link, error) {
		if c.kind() == "bridge" {
			return fakeLink{16 << 10}, nil
		}
		return fakeLink{}, nil
	}
	g := run(t, &memory{net: "train"}, WayCDN, cs, open)
	settles(t, g, "cdn", time.Second)
	settles(t, g, "awg", 20*time.Second)
	if names(g.usable()) == "awg cdn sni" || g.state().Kind != "awg" {
		t.Error("the frozen way is still taken")
	}
	// picked by hand there is nothing to go to
	h := run(t, &memory{}, "sni", cs[2:], open)
	settles(t, h, "sni", 2*time.Second)
	time.Sleep(time.Second)
	settles(t, h, "sni", time.Second)
}

// The apps ask and nothing comes, though the probe is fine.
func TestStalled(t *testing.T) {
	t.Parallel()
	s := allWays()
	g := run(t, &memory{}, WayCDN, []candidate{{s, 0}, {s, 2}}, func(candidate) (Link, error) { return fakeLink{}, nil })
	settles(t, g, "cdn", time.Second)
	g.cur.Load().session.Store(sessionYes)
	g.cur.Load().up.Add(2 * stalledAt)
	settles(t, g, "awg", 15*time.Second)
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
	}), "sni", 8*time.Second)
	settles(t, run(t, &memory{}, WayCDN, []candidate{cs[0], cs[2], cs[3]}, func(c candidate) (Link, error) {
		if c.kind() == "bridge" {
			return nil, errNoRoute
		}
		return fakeLink{}, nil
	}), "awg", 10*time.Second)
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
