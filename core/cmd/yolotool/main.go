// yolotool does on a computer what the app does on a phone: installs a server and checks a link.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/miekg/dns"
	xtun "github.com/xtls/xray-core/proxy/tun"
	"yolovpn/core"
)

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func main() {
	host := flag.String("host", "", "")
	key := flag.String("key", "", "file of the SSH key")
	print := flag.String("fingerprint", "", "")
	program := flag.String("program", "", "yoloserver.gz")
	name := flag.String("name", "", "")
	port := flag.Int("reality-port", 0, "")
	target := flag.String("target", "", "")
	sni := flag.String("sni", "", "")
	out := flag.String("out", "", "where to keep the link")
	resolver := flag.String("dns", "", "DNS to check with: address,name")
	in := flag.String("check", "", "file with a link to check")
	flag.Parse()
	if *in != "" {
		b, err := os.ReadFile(*in)
		check(err)
		s, err := core.Import(string(b))
		check(err)
		own := core.WithCall(s[0])
		for _, l := range own.Links {
			try(core.Server{ID: "x", Name: l.Name, Links: []core.LinkConf{l}}, *resolver)
		}
		return
	}
	s := &core.SSH{Address: *host, User: "root", Fingerprint: *print, Name: *name, RealityPort: *port, Target: *target, ServerName: *sni}
	if *print == "" {
		f, err := core.Fingerprint(s)
		check(err)
		fmt.Println(f)
		return
	}
	k, err := os.ReadFile(*key)
	check(err)
	s.Key = string(k)
	b, err := os.ReadFile(*program)
	check(err)
	servers, err := core.Provision(s, func(string) []byte { return b }, func(m string) { fmt.Println(m) })
	check(err)
	link, err := core.Bundle(servers)
	check(err)
	check(os.WriteFile(*out, []byte(link+"\n"), 0o600))
	for _, l := range servers[0].Links {
		fmt.Println("  ", l.Name)
	}
}

type wire struct {
	in, out chan []byte
	done    chan struct{}
}

func (w wire) Start() error          { return nil }
func (w wire) Close() error          { return nil }
func (w wire) Name() (string, error) { return "", nil }
func (w wire) Index() (int, error)   { return 0, nil }
func (w wire) ReadPacket(b []byte) ([]byte, error) {
	p := <-w.in
	return b[:copy(b, p)], nil
}
func (w wire) WritePacket(h, p []byte) error {
	w.out <- append(append([]byte(nil), h...), p...)
	return nil
}

type nobody struct{}

func (nobody) OwnerUID(int, netip.AddrPort, netip.AddrPort) int { return 1 }
func (nobody) Changed()                                         {}

func try(s core.Server, resolver string) {
	c, _ := core.ParseConfig("{}")
	if a, n, ok := strings.Cut(resolver, ","); ok {
		c.DNS = core.DNSConfig{Address: a, Name: n}
	}
	c.Servers, c.Rooms, c.Default = []core.Server{s}, []core.Room{{ID: "r", Kind: core.RoomVPN}}, "r"
	a, b := make(chan []byte, 4096), make(chan []byte, 4096)
	start := time.Now()
	e, err := core.New(wire{in: a, out: b}, c, nobody{})
	check(err)
	st, err := xtun.NewStack(context.Background(), xtun.StackOptions{Tun: wire{in: b, out: a}, MTU: core.TunMTU, Addresses: []netip.Addr{netip.MustParseAddr("10.77.0.1")}}, nil)
	check(err)
	check(st.Start())
	for {
		var v struct {
			Rooms map[string]struct {
				State, Error string
				Ping         int
			}
		}
		_ = json.Unmarshal([]byte(e.State()), &v)
		if r := v.Rooms["r"]; r.State == "on" {
			fmt.Printf("%s: connected in %v, ping %d ms\n", s.Name, time.Since(start).Round(time.Millisecond), r.Ping)
			break
		} else if r.State == "fail" || time.Since(start) > 15*time.Second {
			fmt.Printf("%s: %s %s\n", s.Name, r.State, r.Error)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	dial := func(to string) net.Conn {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		c, err := st.DialTCP(ctx, netip.MustParseAddrPort(to))
		if err != nil {
			return nil
		}
		time.AfterFunc(8*time.Second, func() { c.Close() })
		return c
	}
	// the DNS, as an app asks it
	for _, name := range []string{"example.com.", "doubleclick.net."} {
		c := dial("172.19.0.2:53")
		if c == nil {
			break
		}
		q := new(dns.Msg)
		q.SetQuestion(name, dns.TypeA)
		t := time.Now()
		dc := dns.Conn{Conn: c}
		_ = dc.WriteMsg(q)
		if m, err := dc.ReadMsg(); err != nil {
			fmt.Println("dns:", name, err)
		} else {
			fmt.Println("dns:", name, dns.RcodeToString[m.Rcode], m.Answer, time.Since(t).Round(time.Millisecond))
		}
	}
	// which address the world sees
	if c := dial("1.1.1.1:80"); c != nil {
		_, _ = io.WriteString(c, "GET /cdn-cgi/trace HTTP/1.1\r\nHost: 1.1.1.1\r\nConnection: close\r\n\r\n")
		b, _ := io.ReadAll(c)
		fmt.Printf("%s\n", b)
	}
	// speed
	if c := dial("104.16.123.96:80"); c != nil {
		_, _ = io.WriteString(c, "GET /__down?bytes=50000000 HTTP/1.1\r\nHost: speed.cloudflare.com\r\nConnection: close\r\n\r\n")
		t := time.Now()
		n, _ := io.Copy(io.Discard, c)
		fmt.Printf("%s: %d bytes, %.0f Mbit/s\n", s.Name, n, float64(n)*8/time.Since(t).Seconds()/1e6)
	}
	e.Stop()
}
