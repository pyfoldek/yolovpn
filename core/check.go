package core

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// Trace is what a site sees of a connection.
type Trace struct {
	IP      string `json:"ip"`
	Country string `json:"country"`
	Error   string `json:"error,omitempty"`
}

func trace(dial func(ctx context.Context, to netip.AddrPort) (net.Conn, error)) Trace {
	t := &http.Transport{DisableKeepAlives: true, TLSHandshakeTimeout: 8 * time.Second,
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			to, err := netip.ParseAddrPort(addr)
			if err != nil {
				return nil, err
			}
			return dial(ctx, to)
		}}
	c := http.Client{Transport: t, Timeout: 12 * time.Second}
	r, err := c.Get("https://1.1.1.1/cdn-cgi/trace")
	if err != nil {
		return Trace{Error: "нет ответа"}
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(r.Body, 8<<10))
	var out Trace
	for _, l := range strings.Split(string(b), "\n") {
		k, v, _ := strings.Cut(l, "=")
		switch k {
		case "ip":
			out.IP = v
		case "loc":
			out.Country = v
		}
	}
	return out
}

// Check compares what the world sees with and without the tunnel, and tries the resolver.
func (e *Engine) Check() string {
	r := e.routes.Load()
	m := r.rooms[r.conf.Default]
	var inside, outside Trace
	dnsOK := false
	done := make(chan struct{}, 3)
	go func() {
		inside = trace(func(ctx context.Context, to netip.AddrPort) (net.Conn, error) {
			if m == nil || m.group == nil {
				return nil, errors.New("no tunnel")
			}
			c, _, err := m.group.dialTCP(ctx, to)
			return c, err
		})
		done <- struct{}{}
	}()
	go func() { outside = trace(directLink{}.DialTCP); done <- struct{}{} }()
	go func() {
		if m != nil && m.group != nil {
			q := []byte{0, 1, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 2, 0, 1}
			b, err := r.dns.ask(e.ctx, m.group, q)
			dnsOK = err == nil && len(b) > 0
		}
		done <- struct{}{}
	}()
	for range 3 {
		<-done
	}
	b, _ := json.Marshal(map[string]any{"inside": inside, "outside": outside, "dns": dnsOK, "encrypted": r.conf.DNS.Name != ""})
	return string(b)
}
