package server

import (
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"context"

	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/proxy"
	"yolovpn/core"
)

func echoes(t *testing.T) string {
	// a loopback address does not go through the stack of WireGuard
	host := ""
	as, _ := net.InterfaceAddrs()
	for _, a := range as {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsGlobalUnicast() {
			host = n.IP.String()
			break
		}
	}
	if host == "" {
		t.Skip("no network")
	}
	l, err := net.Listen("tcp4", host+":0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
	return l.Addr().String()
}

// Every protocol carries a connection, for a client of the start and for one that is let in later, and not for one
// that was thrown out.
func TestWays(t *testing.T) {
	at := echoes(t)
	for _, kind := range Ways {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			c, err := NewConfig("test", "127.0.0.1", 1)
			if err != nil {
				t.Fatal(err)
			}
			p, _ := net.ListenPacket("udp4", "127.0.0.1:0")
			port := p.LocalAddr().(*net.UDPAddr).Port
			p.Close()
			if err := c.PutBridge(kind, "", port); err != nil {
				t.Fatal(err)
			}
			first, err := c.AddClient("first")
			if err != nil {
				t.Fatal(err)
			}
			b := c.Bridges[kind]
			x, err := b.start("127.0.0.1", []string{"192.0.2.0/24"}, c.Clients)
			if err != nil {
				t.Fatal(err)
			}
			defer x.Close()
			later, _ := c.AddClient("later")
			try := func(s *core.Server, i int) error {
				s.Links = append(s.Links[:1:1], c.links(&c.Clients[i])...)
				// the way through the link that the phone gets
				text, err := core.Bundle([]core.Server{*s})
				if err != nil {
					t.Fatal(err)
				}
				got, err := core.Import(text)
				if err != nil || len(got[0].Links) != 2 || got[0].Links[1].Kind != kind {
					t.Fatal(got, err)
				}
				return core.Echo(got[0], 1, netip.MustParseAddrPort(at), 4*time.Second)
			}
			if err := try(first, 0); err != nil {
				t.Fatal("first:", err)
			}
			if err := try(later, 1); err == nil {
				t.Fatal("a stranger was let in")
			}
			h, _ := x.Inbound.GetHandler(context.Background(), inboundTag)
			u := h.Proxy.(proxy.UserManager)
			m, err := (&protocol.User{Email: c.Clients[1].Address, Account: serial.ToTypedMessage(b.account(&c.Clients[1]))}).ToMemoryUser()
			if err == nil {
				err = u.AddUser(context.Background(), m)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := try(later, 1); err != nil {
				t.Fatal("later:", err)
			}
			if n := x.Stats.GetCounter("user>>>" + c.Clients[1].Address + ">>>traffic>>>uplink"); n == nil || n.Value() < 1000 {
				t.Error("the traffic of a guest is not counted")
			}
			_ = u.RemoveUser(context.Background(), c.Clients[1].Address)
			if err := try(later, 1); err == nil {
				t.Fatal("still in")
			}
			k := c.Clients[0]
			k.Door = true
			if b.fits(&k) != (kind != "wg") {
				t.Error("WireGuard is for one phone")
			}
			again := *b
			if err := c.PutBridge(kind, "", 0); err != nil || *c.Bridges[kind] != again {
				t.Error("other keys", err)
			}
		})
	}
}
