package core

import (
	"context"
	"net"
	"net/netip"
	"sync/atomic"
)

// Link carries connections to the internet in one way.
type Link interface {
	DialTCP(ctx context.Context, to netip.AddrPort) (net.Conn, error)
	DialUDP(ctx context.Context) (net.PacketConn, error)
	// Rebind is called when the network under the link has changed.
	Rebind()
	Close()
}

type counters struct{ up, down atomic.Int64 }

type directLink struct{}

func (directLink) DialTCP(ctx context.Context, to netip.AddrPort) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "tcp4", to.String())
}
func (directLink) DialUDP(ctx context.Context) (net.PacketConn, error) {
	return net.ListenPacket("udp4", ":0")
}
func (directLink) Rebind() {}
func (directLink) Close()  {}
