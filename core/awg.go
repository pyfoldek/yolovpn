package core

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/amnezia-vpn/amneziawg-go/v3/conn"
	"github.com/amnezia-vpn/amneziawg-go/v3/device"
	awgtun "github.com/amnezia-vpn/amneziawg-go/v3/tun"
	xtun "github.com/xtls/xray-core/proxy/tun"
)

const awgMTU = 1280

// awgLink is an AmneziaWG tunnel with a small TCP/IP stack on top of it.
type awgLink struct {
	dev   *device.Device
	stack xtun.Stack
	pipe  *packetPipe
}

func hexKey(s string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(b) != 32 {
		return "", errors.New("неверный ключ AmneziaWG")
	}
	return hex.EncodeToString(b), nil
}

// uapi is the configuration in the format of the device.
func (c *AWGConf) uapi(endpoint string) (string, error) {
	var b strings.Builder
	key, err := hexKey(c.PrivateKey)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "private_key=%s\n", key)
	if err := writeParams(&b, c.Params); err != nil {
		return "", err
	}
	if key, err = hexKey(c.PublicKey); err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "replace_peers=true\npublic_key=%s\n", key)
	if c.Preshared != "" {
		if key, err = hexKey(c.Preshared); err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "preshared_key=%s\n", key)
	}
	fmt.Fprintf(&b, "endpoint=%s\n", endpoint)
	if c.Keepalive > 0 {
		fmt.Fprintf(&b, "persistent_keepalive_interval=%d\n", c.Keepalive)
	}
	b.WriteString("allowed_ip=0.0.0.0/0\nallowed_ip=::/0\n")
	return b.String(), nil
}

var awgParams = []string{"jc", "jmin", "jmax", "s1", "s2", "s3", "s4", "h1", "h2", "h3", "h4",
	"i1", "i2", "i3", "i4", "i5", "header_protection_key", "content_padding_addition", "random_trailers"}

func writeParams(b *strings.Builder, params map[string]string) error {
	for _, k := range awgParams {
		if v := params[k]; v != "" {
			if strings.ContainsAny(v, "\r\n") {
				return errors.New("неверный параметр " + k)
			}
			fmt.Fprintf(b, "%s=%s\n", k, v)
		}
	}
	return nil
}

// newAWG brings the tunnel up. With over set its packets go through that link and not straight to the network.
func newAWG(c *AWGConf, over func(context.Context) (net.PacketConn, error)) (*awgLink, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	endpoint, err := resolve(ctx, c.Endpoint)
	if err != nil {
		return nil, err
	}
	mtu := c.MTU
	if mtu < 1200 || mtu > 1420 {
		mtu = awgMTU
	}
	var bind conn.Bind = conn.NewDefaultBind()
	if over != nil {
		mtu, bind = 1200, &chainBind{dial: over}
	}
	var addresses []netip.Addr
	for _, a := range c.Addresses {
		a, _, _ = strings.Cut(strings.TrimSpace(a), "/")
		if ip, err := netip.ParseAddr(a); err == nil {
			addresses = append(addresses, ip)
		}
	}
	if !slices.ContainsFunc(addresses, netip.Addr.Is4) {
		return nil, errors.New("в настройках AmneziaWG нет адреса IPv4")
	}
	conf, err := c.uapi(endpoint)
	if err != nil {
		return nil, err
	}
	l := &awgLink{pipe: newPacketPipe(mtu)}
	l.stack, err = xtun.NewStack(context.Background(), xtun.StackOptions{
		Tun: l.pipe, MTU: uint32(mtu), IdleTimeout: 5 * time.Minute, Addresses: addresses, Remote: true,
	}, nil)
	if err != nil {
		return nil, err
	}
	l.pipe.input = l.stack.Input
	l.dev = device.NewDevice(l.pipe, bind, device.NewLogger(device.LogLevelSilent, ""))
	if err = l.dev.IpcSet(conf); err == nil {
		err = l.dev.Up()
	}
	if err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

func (l *awgLink) DialTCP(ctx context.Context, to netip.AddrPort) (net.Conn, error) {
	return l.stack.DialTCP(ctx, to)
}
func (l *awgLink) DialUDP(context.Context) (net.PacketConn, error) { return l.stack.DialUDP() }

// Rebind moves to the new network; connections inside of the tunnel live on.
func (l *awgLink) Rebind() {
	if l.dev.BindUpdate() == nil {
		l.dev.SendKeepalivesToPeersWithCurrentKeypair()
	}
}
func (l *awgLink) Close() {
	_ = l.stack.Close()
	l.dev.Close()
}

// resolve turns host:port into ip:port with the resolver of the system, IPv4 first.
func resolve(ctx context.Context, hostport string) (string, error) {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		return "", errors.New("неверный адрес сервера")
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return net.JoinHostPort(ip.String(), port), nil
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return "", err
	}
	for _, ip := range ips {
		if ip.Unmap().Is4() {
			return net.JoinHostPort(ip.Unmap().String(), port), nil
		}
	}
	return net.JoinHostPort(ips[0].String(), port), nil
}

// packetPipe joins the device and the stack: a tun for both of them.
type packetPipe struct {
	mtu    int
	out    chan []byte
	pool   sync.Pool
	events chan awgtun.Event
	done   chan struct{}
	once   sync.Once
	input  func([]byte)
}

func newPacketPipe(mtu int) *packetPipe {
	p := &packetPipe{mtu: mtu, out: make(chan []byte, 1024), events: make(chan awgtun.Event, 1), done: make(chan struct{})}
	p.pool.New = func() any { return make([]byte, 0, 1500) }
	p.events <- awgtun.EventUp
	return p
}

// for the stack
func (p *packetPipe) Start() error          { return nil }
func (p *packetPipe) Index() (int, error)   { return 0, nil }
func (p *packetPipe) Name() (string, error) { return "yolo", nil }
func (p *packetPipe) ReadPacket([]byte) ([]byte, error) {
	<-p.done
	return nil, os.ErrClosed
}
func (p *packetPipe) WritePacket(header, payload []byte) error {
	b := append(append(p.pool.Get().([]byte)[:0], header...), payload...)
	select {
	case p.out <- b:
		return nil
	case <-p.done:
		return os.ErrClosed
	}
}

// for the device
func (p *packetPipe) File() *os.File { return nil }
func (p *packetPipe) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	var b []byte
	select {
	case b = <-p.out:
	case <-p.done:
		return 0, os.ErrClosed
	}
	n := 0
	for {
		sizes[n] = copy(bufs[n][offset:], b)
		p.pool.Put(b) //nolint:staticcheck
		if n++; n == len(bufs) {
			return n, nil
		}
		select {
		case b = <-p.out:
		default:
			return n, nil
		}
	}
}
func (p *packetPipe) Write(bufs [][]byte, offset int) (int, error) {
	for _, b := range bufs {
		p.input(b[offset:])
	}
	return len(bufs), nil
}
func (p *packetPipe) MTU() (int, error)           { return p.mtu, nil }
func (p *packetPipe) Events() <-chan awgtun.Event { return p.events }
func (p *packetPipe) BatchSize() int              { return 64 }
func (p *packetPipe) Close() error {
	p.once.Do(func() { close(p.done); close(p.events) })
	return nil
}

// chainBind sends the packets of a tunnel through another link.
type chainBind struct {
	dial func(context.Context) (net.PacketConn, error)
	mu   sync.Mutex
	pc   net.PacketConn
}

type chainEndpoint netip.AddrPort

func (e chainEndpoint) ClearSrc()           {}
func (e chainEndpoint) SrcToString() string { return "" }
func (e chainEndpoint) DstToString() string { return netip.AddrPort(e).String() }
func (e chainEndpoint) DstToBytes() []byte  { b, _ := netip.AddrPort(e).MarshalBinary(); return b }
func (e chainEndpoint) DstIP() netip.Addr   { return netip.AddrPort(e).Addr() }
func (e chainEndpoint) SrcIP() netip.Addr   { return netip.Addr{} }

func (b *chainBind) Open(uint16) ([]conn.ReceiveFunc, uint16, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pc, err := b.dial(ctx)
	if err != nil {
		return nil, 0, err
	}
	b.mu.Lock()
	b.pc = pc
	b.mu.Unlock()
	return []conn.ReceiveFunc{func(packets [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
		n, from, err := pc.ReadFrom(packets[0])
		if err != nil {
			return 0, net.ErrClosed
		}
		u, ok := from.(*net.UDPAddr)
		if !ok {
			return 0, nil
		}
		sizes[0], eps[0] = n, chainEndpoint(netip.AddrPortFrom(u.AddrPort().Addr().Unmap(), uint16(u.Port)))
		return 1, nil
	}}, 1, nil
}
func (b *chainBind) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pc != nil {
		_ = b.pc.Close()
		b.pc = nil
	}
	return nil
}
func (b *chainBind) SetMark(uint32) error { return nil }
func (b *chainBind) Send(bufs [][]byte, ep conn.Endpoint) error {
	b.mu.Lock()
	pc := b.pc
	b.mu.Unlock()
	if pc == nil {
		return net.ErrClosed
	}
	to := net.UDPAddrFromAddrPort(netip.AddrPort(ep.(chainEndpoint)))
	for _, p := range bufs {
		if _, err := pc.WriteTo(p, to); err != nil {
			return err
		}
	}
	return nil
}
func (b *chainBind) ParseEndpoint(s string) (conn.Endpoint, error) {
	a, err := netip.ParseAddrPort(s)
	return chainEndpoint(a), err
}
func (b *chainBind) BatchSize() int { return 1 }
