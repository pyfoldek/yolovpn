package core

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
)

func dnsExchange(c net.Conn, query []byte) ([]byte, error) {
	b := make([]byte, 2+len(query))
	binary.BigEndian.PutUint16(b, uint16(len(query)))
	copy(b[2:], query)
	if _, err := c.Write(b); err != nil {
		return nil, err
	}
	return readFrame(c)
}

func readFrame(r io.Reader) ([]byte, error) {
	var n [2]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return nil, err
	}
	b := make([]byte, binary.BigEndian.Uint16(n[:]))
	_, err := io.ReadFull(r, b)
	return b, err
}

// withTimeout ends f when its time is over, also for connections without deadlines.
func withTimeout(ctx context.Context, d time.Duration, c io.Closer, f func() error) error {
	done := make(chan error, 1)
	go func() { done <- f() }()
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case err := <-done:
		return err
	case <-t.C:
		_ = c.Close()
		return context.DeadlineExceeded
	case <-ctx.Done():
		_ = c.Close()
		return ctx.Err()
	}
}

// probe asks a question through the link: only an answer from the far end proves that it works.
func probe(ctx context.Context, l Link, d DNSConfig, limit time.Duration) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	to, err := netip.ParseAddr(d.Address)
	if err != nil {
		return 0, err
	}
	c, err := l.DialTCP(ctx, netip.AddrPortFrom(to, 53))
	if err != nil {
		return 0, err
	}
	defer c.Close()
	q := new(dns.Msg)
	q.SetQuestion(".", dns.TypeNS)
	b, _ := q.Pack()
	ask := func() error { _, err := dnsExchange(c, b); return err }
	if err := withTimeout(ctx, limit, c, ask); err != nil {
		return 0, err
	}
	// the first question also paid for the handshakes, the second one is the ping
	start := time.Now()
	if err := withTimeout(ctx, limit, c, ask); err != nil {
		return limit, nil
	}
	return time.Since(start), nil
}

type cached struct {
	msg   *dns.Msg
	until time.Time
}

type idleConn struct {
	net.Conn
	via   *active
	since time.Time
}

// place is where a connection to a DNS goes.
type place struct {
	g     *group
	spare bool
}

// resolver answers the questions of the system: from the lists, from memory or through a tunnel.
type resolver struct {
	conf   DNSConfig
	backup *DNSConfig
	traps  bool
	down   time.Time // until then the spare one is asked
	mu     sync.Mutex
	cache  map[string]cached
	idle   map[place][]idleConn
	names  map[netip.Addr]string
}

func newResolver(c DNSConfig, backup *DNSConfig) *resolver {
	return &resolver{conf: c, backup: backup, cache: map[string]cached{}, idle: map[place][]idleConn{}, names: map[netip.Addr]string{}}
}

func (r *resolver) name(ip netip.Addr) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.names[ip]
}

func empty(q *dns.Msg, code int) []byte {
	m := new(dns.Msg)
	m.SetRcode(q, code)
	m.RecursionAvailable = true
	b, _ := m.Pack()
	return b
}

// answer returns the reply and the name that was asked for. g is nil for the open network.
func (r *resolver) answer(ctx context.Context, g *group, query []byte, blocked func(string) bool) ([]byte, string, bool) {
	q := new(dns.Msg)
	if err := q.Unpack(query); err != nil || len(q.Question) != 1 {
		return nil, "", false
	}
	question := q.Question[0]
	name := strings.ToLower(strings.TrimSuffix(question.Name, "."))
	if blocked(name) {
		if !r.traps {
			return empty(q, dns.RcodeNameError), name, true
		}
		m := new(dns.Msg)
		m.SetReply(q)
		m.RecursionAvailable = true
		if question.Qtype == dns.TypeA {
			m.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: question.Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 300}, A: trapAddr.AsSlice()}}
		}
		b, _ := m.Pack()
		return b, name, true
	}
	if question.Qtype == dns.TypeAAAA {
		// there is no IPv6 in the tunnel, so nobody has to try it
		return empty(q, dns.RcodeSuccess), name, false
	}
	key := strings.ToLower(question.Name) + "/" + dns.TypeToString[question.Qtype]
	if g != nil {
		key = g.name + "/" + key
	}
	r.mu.Lock()
	hit, ok := r.cache[key]
	r.mu.Unlock()
	if ok && time.Now().Before(hit.until) {
		m := hit.msg.Copy()
		m.Id = q.Id
		b, _ := m.Pack()
		return b, name, false
	}
	b, err := r.ask(ctx, g, query)
	if err != nil {
		return empty(q, dns.RcodeServerFailure), name, false
	}
	m := new(dns.Msg)
	if m.Unpack(b) == nil {
		r.remember(key, name, m)
	}
	return b, name, false
}

func (r *resolver) remember(key, name string, m *dns.Msg) {
	ttl := uint32(3600)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.names) > 8192 {
		clear(r.names)
	}
	for _, a := range m.Answer {
		ttl = min(ttl, a.Header().Ttl)
		if v, ok := a.(*dns.A); ok {
			if ip, ok := netip.AddrFromSlice(v.A.To4()); ok {
				r.names[ip] = name
			}
		}
	}
	if m.Rcode == dns.RcodeSuccess && len(m.Answer) > 0 && ttl > 0 {
		if len(r.cache) > 4096 {
			clear(r.cache)
		}
		r.cache[key] = cached{m, time.Now().Add(time.Duration(ttl) * time.Second)}
	}
}

func (r *resolver) spare() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return time.Now().Before(r.down)
}

// ask goes to the DNS, and to the spare one through the same tunnel if there is no answer.
func (r *resolver) ask(ctx context.Context, g *group, query []byte) ([]byte, error) {
	first, second := 2500*time.Millisecond, 6*time.Second
	if g != nil && g.slow() {
		first, second = 9*time.Second, 9*time.Second
	}
	if r.backup == nil {
		return r.askAt(ctx, place{g, false}, query, max(second, 8*time.Second))
	}
	if !r.spare() {
		if b, err := r.askAt(ctx, place{g, false}, query, first); err == nil {
			return b, nil
		}
	}
	b, err := r.askAt(ctx, place{g, true}, query, second)
	if err == nil {
		// the tunnel works, so it is the DNS that does not. In a minute it gets another chance
		r.mu.Lock()
		if !time.Now().Before(r.down) {
			r.down = time.Now().Add(time.Minute)
		}
		r.mu.Unlock()
	}
	return b, err
}

func (r *resolver) askAt(ctx context.Context, at place, query []byte, limit time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	g := at.g
	var last error
	one := 4 * time.Second
	if g != nil && g.slow() {
		one = limit
	}
	for try := 0; try < 3 && ctx.Err() == nil; try++ {
		c, fresh, err := r.conn(ctx, at)
		if err != nil {
			return nil, err
		}
		var b []byte
		last = withTimeout(ctx, one, c, func() (err error) { b, err = dnsExchange(c, query); return })
		if last == nil && len(b) > 2 && b[0] == query[0] && b[1] == query[1] {
			if c.via != nil {
				c.via.up.Add(int64(len(query)))
				c.via.down.Add(int64(len(b)))
			}
			c.since = time.Now()
			r.mu.Lock()
			if len(r.idle[at]) < 4 {
				r.idle[at] = append(r.idle[at], c)
				r.mu.Unlock()
			} else {
				r.mu.Unlock()
				_ = c.Close()
			}
			return b, nil
		}
		_ = c.Close()
		if last == nil {
			last = errors.New("ответ на другой вопрос")
		}
		if fresh && g != nil {
			g.check()
		}
	}
	return nil, last
}

func (r *resolver) conn(ctx context.Context, at place) (idleConn, bool, error) {
	g, conf := at.g, r.conf
	if at.spare {
		conf = *r.backup
	}
	r.mu.Lock()
	for l := r.idle[at]; len(l) > 0; l = r.idle[at] {
		c := l[len(l)-1]
		r.idle[at] = l[:len(l)-1]
		if time.Since(c.since) < 8*time.Second && (g == nil || g.cur.Load() == c.via) {
			r.mu.Unlock()
			return c, false, nil
		}
		go c.Close()
	}
	r.mu.Unlock()
	ip, err := netip.ParseAddr(conf.Address)
	if err != nil {
		return idleConn{}, false, err
	}
	port := uint16(53)
	if conf.Name != "" {
		port = 853
	}
	var c net.Conn
	var via *active
	if g == nil {
		c, err = directLink{}.DialTCP(ctx, netip.AddrPortFrom(ip, port))
	} else {
		c, via, err = g.dialTCP(ctx, netip.AddrPortFrom(ip, port))
	}
	if err != nil {
		return idleConn{}, false, err
	}
	if conf.Name != "" {
		t := tls.Client(c, &tls.Config{ServerName: conf.Name, MinVersion: tls.VersionTLS12})
		if err := withTimeout(ctx, 5*time.Second, c, t.Handshake); err != nil {
			_ = c.Close()
			return idleConn{}, false, err
		}
		c = t
	}
	return idleConn{Conn: c, via: via}, true, nil
}

func (r *resolver) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, l := range r.idle {
		for _, c := range l {
			go c.Close()
		}
	}
	clear(r.idle)
}
