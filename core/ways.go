package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"slices"
	"time"

	"github.com/miekg/dns"
)

// The ways to a server by the names that the user picks them by. A link kind may hold more than one of them.
const (
	WayCDN  = "cdn"  // the default: the CDN first, and the others when it does not answer
	WayFast = "fast" // never a bypass
)

func (l *LinkConf) way() string {
	switch {
	case l.Kind == "awg" && l.AWG != nil && len(l.AWG.Params) == 0:
		return "wg"
	case l.Kind != "bridge":
		return l.Kind
	case bytes.Contains(l.Xray, []byte(`"xdriveSettings"`)):
		return "s3"
	case bytes.Contains(l.Xray, []byte(`"realitySettings"`)):
		return "sni"
	}
	return "cdn"
}

func (c candidate) way() string { return c.server.Links[c.link].way() }

// allowed leaves the ways that the user agrees to. The CDN has a limit for everybody together, so it alone may be replaced.
func allowed(cs []candidate, prefer string) []candidate {
	if prefer == "" || prefer == WayCDN {
		return cs
	}
	return slices.DeleteFunc(slices.Clone(cs), func(c candidate) bool {
		if prefer == WayFast {
			return c.kind() == "bridge"
		}
		return c.way() != prefer
	})
}

// fillKeys completes the WireGuard links of a server: it does not know the private key of the phone, but it is the
// same one as for AmneziaWG.
func fillKeys(s *Server) {
	i := slices.IndexFunc(s.Links, func(l LinkConf) bool { return l.Kind == "awg" && l.AWG != nil })
	if i < 0 {
		return
	}
	s.Links = slices.Clone(s.Links)
	from := s.Links[i].AWG
	for j := range s.Links {
		if l := &s.Links[j]; l.Kind == "wg" && l.AWG != nil && l.AWG.PrivateKey == "" {
			a := *l.AWG
			a.PrivateKey, a.Addresses, a.Preshared = from.PrivateKey, from.Addresses, from.Preshared
			l.AWG = &a
		}
	}
}

// Some networks let a connection to a foreign address through and freeze it after some 16 KB. The short question of
// the probe gets its answer there, and then no page loads. So a way over TCP is also given something heavier once.
const (
	heavyBytes = 48 << 10
	badFor     = time.Hour
	goodFor    = 24 * time.Hour
)

var errFrozen = errors.New("соединение замирает")

// heavy: the ways over UDP have no connection that could freeze.
func (c candidate) heavy() bool {
	w := c.way()
	return w == "xray" || w == "ss" || w == "sni" || w == "cdn"
}

// heavy asks the DNS the same thing until enough has come. Only silence in the middle counts as frozen.
func heavy(ctx context.Context, l Link, d DNSConfig, silence time.Duration) error {
	to, err := netip.ParseAddr(d.Address)
	if err != nil {
		return err
	}
	c, err := l.DialTCP(ctx, netip.AddrPortFrom(to, 53))
	if err != nil {
		return err
	}
	defer c.Close()
	q := new(dns.Msg)
	// the keys of the root are the longest short question
	q.SetQuestion(".", dns.TypeDNSKEY)
	b, _ := q.Pack()
	one := binary.BigEndian.AppendUint16(nil, uint16(len(b)))
	one = append(one, b...)
	// random IDs, so that the packets are not all alike
	batch := func(n int) []byte {
		out := make([]byte, 0, n*len(one))
		for range n {
			at := len(out)
			out = append(out, one...)
			_, _ = rand.Read(out[at+2 : at+4])
		}
		return out
	}
	got := 0
	for range 40 {
		if got >= heavyBytes {
			return nil
		}
		const n = 32
		if _, err := c.Write(batch(n)); err != nil {
			return err
		}
		for range n {
			var a []byte
			// ctx may end as well, that says nothing about the way
			err := withTimeout(ctx, silence, c, func() (err error) { a, err = readFrame(c); return })
			if err != nil {
				if got > 0 && errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
					return errFrozen
				}
				if errors.Is(err, io.EOF) {
					// the DNS has had enough of the questions
					return nil
				}
				return err
			}
			got += len(a) + 2
		}
	}
	return nil
}

// weigh checks the link in use once in a network and leaves it if it freezes.
func (g *group) weigh(a *active) {
	if !a.heavy() || len(g.candidates) < 2 || !g.memory.weighing(a.key()) {
		return
	}
	for i := range 2 {
		ctx, cancel := context.WithTimeout(g.ctx, 40*time.Second)
		err := heavy(ctx, a, g.dns, g.silence)
		cancel()
		if g.cur.Load() != a {
			// it was cut in the middle, so nothing is known
			g.memory.forget(a.key())
			return
		}
		if errors.Is(err, context.DeadlineExceeded) && i == 0 {
			// so slow that it is as good as frozen, or an accident
			continue
		}
		if err != errFrozen && !errors.Is(err, context.DeadlineExceeded) {
			return
		}
		// it must be the weight and not a network that is gone
		if _, err := g.probe(g.ctx, a, a.patience(5*time.Second)); err != nil {
			g.memory.forget(a.key())
			return
		}
	}
	g.leave(a)
}

// leave marks the way as one that does not work here and asks for another.
func (g *group) leave(a *active) {
	g.memory.spoil(a.key())
	select {
	case g.frozen <- struct{}{}:
	default:
	}
}

// usable are the ways that are not known to freeze here. If all of them do, any is better than none.
func (g *group) usable() []candidate {
	out := slices.DeleteFunc(slices.Clone(g.candidates), func(c candidate) bool { return g.memory.spoiled(c.key()) })
	if len(out) == 0 {
		return g.candidates
	}
	return out
}

type weight struct {
	bad bool
	at  time.Time
}

// weighing says whether the way has to be weighed here, and takes it for good until it turns out otherwise.
func (m *memory) weighing(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.weights == nil {
		m.weights = map[string]weight{}
	}
	key = m.net + "/" + key
	w, ok := m.weights[key]
	if ok && time.Since(w.at) < goodFor && !(w.bad && time.Since(w.at) > badFor) {
		return false
	}
	m.weights[key] = weight{at: time.Now()}
	return true
}

func (m *memory) forget(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.weights, m.net+"/"+key)
}

func (m *memory) spoil(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.weights == nil {
		m.weights = map[string]weight{}
	}
	m.weights[m.net+"/"+key] = weight{bad: true, at: time.Now()}
}

func (m *memory) spoiled(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.weights[m.net+"/"+key]
	return w.bad && time.Since(w.at) < badFor
}

// Echo sends some text over one way to an address that gives it back, for trying a way out.
func Echo(s Server, link int, at netip.AddrPort, limit time.Duration) error {
	fillKeys(&s)
	l, err := openLink(s.Links[link])
	if err != nil {
		return err
	}
	defer l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	c, err := l.DialTCP(ctx, at)
	if err != nil {
		return err
	}
	defer c.Close()
	text := bytes.Repeat([]byte("yolo"), 10000)
	go func() { _, _ = c.Write(text) }()
	got := make([]byte, len(text))
	err = withTimeout(ctx, limit, c, func() error { _, err := io.ReadFull(c, got); return err })
	if err == nil && !bytes.Equal(got, text) {
		err = errors.New("something else came back")
	}
	return err
}

func openLink(l LinkConf) (Link, error) {
	if l.Kind == "call" && l.AWG != nil {
		return newAWG(l.AWG, func(context.Context) (net.PacketConn, error) { return dialCall() })
	}
	if l.AWG != nil {
		return newAWG(l.AWG, nil)
	}
	return newXray(l.Xray)
}
