package core

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"
)

// The datagrams of the session. The server keeps the port towards the world, so a call goes on when the tunnel changes,
// and with a second network every packet of a call goes both ways: the first one to arrive counts.

const (
	DatagramFirst byte = iota + 1 // id 8, number 4, address 6, token 32, bytes
	DatagramSend                  // id 8, number 4, address 6, bytes
	DatagramWho                   // id 8: the server does not know it
	DatagramHere                  // id 8: the server knows it now
	DatagramBack                  // id 8, number 4, address 6, bytes
	// DatagramTwice asks for answers on every way
	DatagramTwice byte = 0x10
	DatagramHead       = 1 + 8 + 4 + 6
)

// Seen drops what has come before.
type Seen struct {
	mu   sync.Mutex
	last [1024]uint64
}

func (s *Seen) Again(n uint32) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last[n%1024] == uint64(n)+1 {
		return true
	}
	s.last[n%1024] = uint64(n) + 1
	return false
}

func AppendAddr(b []byte, a netip.AddrPort) []byte {
	ip := a.Addr().Unmap().As4()
	return binary.BigEndian.AppendUint16(append(b, ip[:]...), a.Port())
}

func ReadAddr(b []byte) netip.AddrPort {
	return netip.AddrPortFrom(netip.AddrFrom4([4]byte(b[:4])), binary.BigEndian.Uint16(b[4:]))
}

type datagram struct {
	b    []byte
	from netip.AddrPort
}

type datagrams struct {
	g      *group
	server *Server
	token  [32]byte
	id     [8]byte
	twice  bool
	n      atomic.Uint32
	sure   atomic.Bool
	seen   Seen
	in     chan datagram
	done   chan struct{}
	once   sync.Once
	mu     sync.Mutex
	ways   map[*active]net.PacketConn
}

// openUDP opens a port for an app.
func (g *group) openUDP(ctx context.Context, to netip.AddrPort, noise bool) (net.PacketConn, *active, error) {
	a, err := g.wait(ctx)
	if err != nil {
		return nil, nil, err
	}
	if noise {
		g.noisy()
	}
	if a.session.Load() != 0 {
		if t, ok := a.server.token(); ok {
			d := &datagrams{g: g, server: a.server, token: t, in: make(chan datagram, 256), done: make(chan struct{}), ways: map[*active]net.PacketConn{},
				// QUIC and DNS repeat what is lost by themselves
				twice: to.Port() != 443 && to.Port() != 53}
			_, _ = rand.Read(d.id[:])
			return d, nil, nil
		}
	}
	pc, err := a.DialUDP(ctx)
	return pc, a, err
}

func (d *datagrams) way(a *active) net.PacketConn {
	d.mu.Lock()
	defer d.mu.Unlock()
	if pc := d.ways[a]; pc != nil {
		return pc
	}
	select {
	case <-d.done:
		return nil
	default:
	}
	ctx, cancel := context.WithTimeout(d.g.ctx, 5*time.Second)
	defer cancel()
	pc, err := a.DialUDP(ctx)
	if err != nil {
		return nil
	}
	d.ways[a] = pc
	go d.listen(a, pc)
	return pc
}

func (d *datagrams) listen(a *active, pc net.PacketConn) {
	defer func() {
		_ = pc.Close()
		d.mu.Lock()
		if d.ways[a] == pc {
			delete(d.ways, a)
		}
		d.mu.Unlock()
	}()
	p := make([]byte, 65535)
	for {
		n, _, err := pc.ReadFrom(p)
		if err != nil {
			return
		}
		if n < 9 || [8]byte(p[1:9]) != d.id {
			continue
		}
		a.down.Add(int64(n))
		switch p[0] {
		case DatagramWho:
			d.sure.Store(false)
		case DatagramHere:
			d.sure.Store(true)
		case DatagramBack:
			if n < DatagramHead || d.seen.Again(binary.BigEndian.Uint32(p[9:])) {
				continue
			}
			select {
			case d.in <- datagram{append([]byte(nil), p[DatagramHead:n]...), ReadAddr(p[13:])}:
			case <-d.done:
				return
			default:
			}
		}
	}
}

func (d *datagrams) WriteTo(p []byte, to net.Addr) (int, error) {
	u, ok := to.(*net.UDPAddr)
	if !ok || !u.AddrPort().Addr().Unmap().Is4() {
		return 0, net.InvalidAddrError("IPv4 only")
	}
	select {
	case <-d.done:
		return 0, net.ErrClosed
	default:
	}
	var second *active
	if d.twice {
		second = d.g.secondFor(d.server)
	}
	sure := d.sure.Load()
	b := make([]byte, 0, DatagramHead+32+len(p))
	kind := DatagramSend
	if !sure {
		kind = DatagramFirst
	}
	if second != nil {
		kind |= DatagramTwice
	}
	b = append(append(b, kind), d.id[:]...)
	b = binary.BigEndian.AppendUint32(b, d.n.Add(1))
	b = AppendAddr(b, u.AddrPort())
	if !sure {
		b = append(b, d.token[:]...)
	}
	b = append(b, p...)
	at := net.UDPAddrFromAddrPort(SessionAt)
	for _, a := range []*active{d.g.cur.Load(), second} {
		if a == nil || a.server.ID != d.server.ID {
			continue
		}
		if pc := d.way(a); pc != nil {
			if _, err := pc.WriteTo(b, at); err == nil {
				a.up.Add(int64(len(b)))
			}
		}
	}
	// what is lost is lost, that is how datagrams are
	return len(p), nil
}

func (d *datagrams) ReadFrom(p []byte) (int, net.Addr, error) {
	select {
	case m := <-d.in:
		return copy(p, m.b), net.UDPAddrFromAddrPort(m.from), nil
	case <-d.done:
		return 0, nil, net.ErrClosed
	}
}

func (d *datagrams) Close() error {
	d.once.Do(func() {
		close(d.done)
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, pc := range d.ways {
			go pc.Close()
		}
	})
	return nil
}
func (d *datagrams) LocalAddr() net.Addr              { return &net.UDPAddr{} }
func (d *datagrams) SetDeadline(time.Time) error      { return nil }
func (d *datagrams) SetReadDeadline(time.Time) error  { return nil }
func (d *datagrams) SetWriteDeadline(time.Time) error { return nil }
