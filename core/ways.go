package core

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"slices"
	"time"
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
