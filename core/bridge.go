package core

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A "bridge" is a way for networks that let only a list of addresses through. The phone talks to something that is on
// the list: a storage of files, a CDN or a machine of one's own, and that one is what reaches the server.
// It is slower than the others or costs money, so it is taken last and left as soon as another way works.

const (
	bridgeHead  = 3 * time.Second // what the other ways get before it is tried
	bridgeAgain = 3 * time.Minute // how often the others are tried while it is in use
	bridgeSoon  = 20 * time.Second
	stalledAt   = 24 << 10         // sent without a single byte in return
	bridgePing  = 14 * time.Second // Gcore gives up a silent way after about 30
)

// slow says whether the way goes through a storage, where every new connection takes about a second.
func (c candidate) slow() bool {
	l := c.server.Links[c.link]
	return l.Kind == "bridge" && bytes.Contains(l.Xray, []byte(`"xdriveSettings"`))
}

// sni says whether the way goes straight to the server, under the name of a known site.
func (c candidate) sni() bool {
	return bytes.Contains(c.server.Links[c.link].Xray, []byte(`"realitySettings"`))
}

// slow is about the link in use.
func (g *group) slow() bool {
	a := g.cur.Load()
	return a != nil && a.candidate.slow()
}

// patience is how long an answer through a link may take.
func (c candidate) patience(usual time.Duration) time.Duration {
	if c.slow() {
		return max(3*usual, 15*time.Second)
	}
	return usual
}

// Relay is the way over a machine that hands everything it gets on to the server. Reality goes through as it is,
// so that machine sees nothing and needs no keys.
func Relay(s Server, address string) (*LinkConf, error) {
	host, p, err := net.SplitHostPort(strings.TrimSpace(address))
	if err != nil {
		host, p = strings.Trim(strings.TrimSpace(address), "[]"), "443"
	}
	port, err := strconv.Atoi(p)
	if err != nil || port < 1 || port > 65535 || host == "" || strings.ContainsAny(host, "/ ") {
		return nil, errors.New("нужен адрес вида 1.2.3.4:443")
	}
	for _, l := range s.Links {
		if l.Kind != "xray" {
			continue
		}
		var o map[string]any
		if err := json.Unmarshal(l.Xray, &o); err != nil {
			return nil, err
		}
		set, _ := o["settings"].(map[string]any)
		if set == nil || set["address"] == nil {
			return nil, errors.New("у этого сервера непривычная настройка Reality")
		}
		set["address"], set["port"] = host, port
		b, err := json.Marshal(o)
		return &LinkConf{Kind: "bridge", Name: "Посредник", Xray: b}, err
	}
	return nil, errors.New("у сервера нет Reality, посреднику нечего передавать")
}

// Try opens an outbound of Xray once and asks the DNS through it.
func Try(ctx context.Context, outbound json.RawMessage, limit time.Duration) error {
	l, err := newXray(outbound)
	if err != nil {
		return err
	}
	defer l.Close()
	_, err = probe(ctx, l, DNSConfig{Address: "9.9.9.9", Name: "dns.quad9.net"}, limit)
	return err
}

// whitelisted says whether this network lets only known sites through: one of the list answers, the others do not.
// Nothing of the user is in these handshakes, and they go past the tunnel, as those of the servers do.
func whitelisted(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	any := func(names ...string) bool {
		got := make(chan bool, len(names))
		for _, n := range names {
			go func() {
				d := tls.Dialer{Config: &tls.Config{ServerName: n}}
				c, err := d.DialContext(ctx, "tcp4", net.JoinHostPort(n, "443"))
				if err == nil {
					_ = c.Close()
				}
				got <- err == nil
			}()
		}
		for range names {
			if <-got {
				return true
			}
		}
		return false
	}
	known := make(chan bool, 1)
	go func() { known <- any("ya.ru", "vk.com") }()
	other := any("www.wikipedia.org", "www.debian.org", "www.python.org")
	return <-known && !other
}

// look finds out why nothing works, at most once in a minute.
func (g *group) look() {
	now := time.Now().Unix()
	if at := g.looked.Load(); now-at < 60 || !g.looked.CompareAndSwap(at, now) {
		return
	}
	go func() {
		w := whitelisted(g.ctx)
		if g.listed.Swap(w) != w {
			g.changed()
		}
	}()
}

// ping keeps the streams on a bridge awake: a CDN closes what says nothing for a while. All at once, so that the radio
// of the phone wakes up once and not for every stream.
func (g *group) ping() {
	g.mu.Lock()
	l := slices.Collect(maps.Keys(g.streams))
	g.mu.Unlock()
	for _, s := range l {
		s.Ping()
	}
}

// quic is what is refused in a slow way: apps go over to TCP then, which gets along with it far better.
func (g *group) quic(to netip.AddrPort) bool { return to.Port() == 443 && g.slow() }

// OpenLink opens one way on its own, for tests.
func OpenLink(l LinkConf) (Link, error) {
	return newXray(l.Xray)
}
