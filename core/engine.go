package core

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xtls/xray-core/common/buf"
	clog "github.com/xtls/xray-core/common/log"
	xnet "github.com/xtls/xray-core/common/net"
	ptls "github.com/xtls/xray-core/common/protocol/tls"
	xtun "github.com/xtls/xray-core/proxy/tun"
)

const TunMTU = 9000

type silence struct{}

func (silence) Handle(clog.Message) {}

// The engines name the hosts of connections in their logs. Nobody has to read that.
func init() { clog.RegisterHandler(silence{}) }

// Platform is what the engine asks the system about.
type Platform interface {
	// OwnerUID returns the app that a connection belongs to, or -1.
	OwnerUID(proto int, src, dst netip.AddrPort) int
	Changed()
}

type room struct {
	Room
	group *group // for vpn and chain
	entry *group // for chain
	err   string
}

// routes is one configuration at work; a new one replaces it as a whole.
type routes struct {
	conf   *Config
	rooms  map[string]*room
	groups map[string]*group
	apps   map[int]string
	filter *filter
	dns    *resolver
}

type flowKey struct {
	uid  int
	host string
}

// Flow is what an app exchanged with a host.
type Flow struct {
	UID     int    `json:"uid"`
	Host    string `json:"host"`
	Room    string `json:"room"`
	Up      int64  `json:"up"`
	Down    int64  `json:"down"`
	Count   int    `json:"count"`
	Blocked bool   `json:"blocked"`
	Last    int64  `json:"last"`
	c       *counters
}

type Engine struct {
	platform Platform
	stack    xtun.Stack // of the tun in use, guarded by updating
	tun      xtun.Tun
	routes   atomic.Pointer[routes]
	total    counters
	open     atomic.Int64
	mu       sync.Mutex
	flows    map[flowKey]*Flow
	ctx      context.Context
	cancel   context.CancelFunc
	updating sync.Mutex
	memory   *memory
	second   bool
	traps    atomic.Int32
	conns    map[net.Conn]int // of the apps, with their uid
}

func ParseConfig(s string) (*Config, error) {
	c := new(Config)
	if err := json.Unmarshal([]byte(s), c); err != nil {
		return nil, err
	}
	if c.DNS.Address == "" {
		c.DNS = DNSConfig{"9.9.9.9", "dns.quad9.net"}
	}
	if _, err := netip.ParseAddr(c.DNS.Address); err != nil {
		return nil, errors.New("адрес DNS должен быть IP")
	}
	return c, nil
}

func New(tun xtun.Tun, c *Config, p Platform) (*Engine, error) {
	e := &Engine{platform: p, flows: map[flowKey]*Flow{}, conns: map[net.Conn]int{}, memory: &memory{lessons: map[string]map[string]Lesson{}}}
	if e.memory.net = c.Network; c.Lessons != nil {
		e.memory.lessons = c.Lessons
	}
	if b, ok := p.(Binder); ok {
		f := b.BindSecond
		bindSecond.Store(&f)
	}
	e.ctx, e.cancel = context.WithCancel(context.Background())
	e.Update(c)
	if err := e.Attach(tun); err != nil {
		e.Stop()
		return nil, err
	}
	return e, nil
}

// Attach takes a new tun in place of the one in use. The tunnels go on.
func (e *Engine) Attach(tun xtun.Tun) error {
	stack, err := xtun.NewStack(e.ctx, xtun.StackOptions{Tun: tun, MTU: TunMTU, IdleTimeout: 5 * time.Minute}, e)
	if err == nil {
		err = stack.Start()
	}
	if err != nil {
		_ = tun.Close()
		return err
	}
	e.updating.Lock()
	old, oldTun := e.stack, e.tun
	e.stack, e.tun = stack, tun
	e.updating.Unlock()
	if old != nil {
		_ = old.Close()
		_ = oldTun.Close()
	}
	return nil
}

func signature(cs []candidate, c *Config, extra string) string {
	var ls []any
	for _, k := range cs {
		ls = append(ls, k.server.ID, k.server.Links[k.link])
	}
	b, _ := json.Marshal([]any{ls, c.DNS, c.Backup, c.Prefer, c.Bypass, extra})
	return string(b)
}

// Update takes a new configuration. Tunnels that did not change go on, and so do connections in them.
func (e *Engine) Update(c *Config) {
	e.updating.Lock()
	defer e.updating.Unlock()
	withCall(c)
	old := e.routes.Load()
	r := &routes{conf: c, rooms: map[string]*room{}, groups: map[string]*group{}, apps: map[int]string{}, filter: newFilter(c), dns: newResolver(c.DNS, c.Backup)}
	r.dns.traps = c.Traps
	var fresh []*group
	take := func(sig string, make func() *group) *group {
		if g := r.groups[sig]; g != nil {
			return g
		}
		var g *group
		if old != nil {
			g = old.groups[sig]
		}
		if g == nil {
			g = make()
			fresh = append(fresh, g)
		}
		r.groups[sig] = g
		return g
	}
	plain := func(ids []string) *group {
		cs := candidatesOf(c, ids, "")
		if len(cs) == 0 {
			return nil
		}
		sig := signature(cs, c, "")
		return take(sig, func() *group {
			return newGroup(sig, c, e.memory, c.Prefer == "stealth", cs, func(k candidate, mask int) (Link, error) {
				l := k.server.Links[k.link]
				if _, own := k.server.token(); own {
					l = disguise(l, mask)
				}
				if l.Kind == "call" && l.AWG != nil {
					return newAWG(l.AWG, func(context.Context) (net.PacketConn, error) { return dialCall() })
				}
				if l.Kind == "awg" && l.AWG != nil {
					return newAWG(l.AWG, nil)
				}
				return newXray(l.Xray)
			}, e.platform.Changed)
		})
	}
	for _, conf := range c.Rooms {
		m := &room{Room: conf}
		switch conf.Kind {
		case RoomVPN:
			if m.group = plain(conf.Servers); m.group == nil {
				m.err = "нет серверов"
			}
		case RoomChain:
			out := candidatesOf(c, []string{conf.Exit}, "awg")
			if conf.Entry == "" || conf.Exit == "" || conf.Entry == conf.Exit {
				m.err = "для цепочки нужны два разных сервера"
			} else if len(out) == 0 {
				m.err = "выходу цепочки нужен AmneziaWG"
			} else if m.entry = plain([]string{conf.Entry}); m.entry == nil {
				m.err = "нет входного сервера"
			} else {
				entry := m.entry
				sig := signature(out, c, "через "+entry.name)
				m.group = take(sig, func() *group {
					g := newGroup(sig, c, e.memory, false, out, func(k candidate, _ int) (Link, error) {
						return newAWG(k.server.Links[k.link].AWG, func(ctx context.Context) (net.PacketConn, error) {
							a, err := entry.wait(ctx)
							if err != nil {
								return nil, err
							}
							return a.DialUDP(ctx)
						})
					}, e.platform.Changed)
					entry.mu.Lock()
					entry.followers = append(entry.followers, g)
					entry.mu.Unlock()
					return g
				})
			}
		}
		r.rooms[conf.ID] = m
	}
	for uid, id := range c.Apps {
		if n, err := strconv.Atoi(uid); err == nil {
			r.apps[n] = id
		}
	}
	twin := int32(twinOff)
	switch c.Twin {
	case "guard":
		twin = twinGuard
	case "sum":
		twin = twinSum
	}
	entries := map[*group]bool{}
	for _, m := range r.rooms {
		// the second network goes around the first server of a chain, so a chain never uses it
		if m.Kind == RoomChain && m.group != nil {
			entries[m.group] = true
		}
	}
	for _, g := range r.groups {
		if entries[g] {
			g.twin.Store(twinOff)
		} else {
			g.twin.Store(twin)
		}
	}
	for _, g := range fresh {
		g.setSecond(e.second)
	}
	e.routes.Store(r)
	e.cutBlocked(r)
	for _, g := range fresh {
		g.start()
	}
	if old != nil {
		old.dns.close()
		for sig, g := range old.groups {
			if r.groups[sig] != g {
				g.cancel()
			}
		}
	}
}

func (e *Engine) Stop() {
	e.cancel()
	e.updating.Lock()
	defer e.updating.Unlock()
	if e.stack != nil {
		_ = e.stack.Close()
		_ = e.tun.Close()
	}
	if r := e.routes.Load(); r != nil {
		r.dns.close()
		for _, g := range r.groups {
			g.cancel()
		}
	}
}

// NetworkChanged moves the tunnels to the new network.
func (e *Engine) NetworkChanged() {
	r := e.routes.Load()
	r.dns.close()
	for _, g := range r.groups {
		go g.rebind()
	}
}

// SetNetwork names the network that the phone is in, so that what works in it can be remembered.
func (e *Engine) SetNetwork(id string) {
	e.memory.mu.Lock()
	same := e.memory.net == id
	e.memory.net = id
	e.memory.mu.Unlock()
	if !same && id != "" {
		for _, g := range e.routes.Load().groups {
			g.learned()
		}
	}
}

// SetSecond says whether the second network can be used.
func (e *Engine) SetSecond(on bool) {
	e.updating.Lock()
	defer e.updating.Unlock()
	e.second = on
	for _, g := range e.routes.Load().groups {
		g.setSecond(on)
	}
}

// Learned gives the lessons, so that they can be kept.
func (e *Engine) Learned() string {
	b, _ := json.Marshal(e.memory.export())
	return string(b)
}

// cutBlocked ends what is already open for the apps that have just lost the network.
func (e *Engine) cutBlocked(r *routes) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for c, uid := range e.conns {
		if m := r.room(uid); m == nil || m.Kind == RoomBlock {
			go c.Close()
		}
	}
}

func (r *routes) room(uid int) *room {
	if m := r.rooms[r.apps[uid]]; m != nil {
		return m
	}
	return r.rooms[r.conf.Default]
}

func (e *Engine) flow(uid int, host, roomID string, blocked bool) *counters {
	e.mu.Lock()
	defer e.mu.Unlock()
	k := flowKey{uid, host}
	f := e.flows[k]
	if f == nil {
		if len(e.flows) >= 1000 {
			var oldest flowKey
			last := int64(1<<63 - 1)
			for k, f := range e.flows {
				if f.Last < last {
					oldest, last = k, f.Last
				}
			}
			delete(e.flows, oldest)
		}
		f = &Flow{UID: uid, Host: host, c: new(counters)}
		e.flows[k] = f
	}
	f.Room, f.Blocked, f.Last = roomID, blocked, time.Now().UnixMilli()
	f.Count++
	return f.c
}

// HandleConnection takes every connection that an app opens.
func (e *Engine) HandleConnection(conn net.Conn, dest xnet.Destination) {
	defer conn.Close()
	e.open.Add(1)
	defer e.open.Add(-1)
	src, ok := addrPort(conn.RemoteAddr())
	ip, ok2 := netip.AddrFromSlice(dest.Address.IP())
	if !ok || !ok2 {
		return
	}
	dst := netip.AddrPortFrom(ip.Unmap(), uint16(dest.Port))
	udp := dest.Network == xnet.Network_UDP
	proto := 6
	if udp {
		proto = 17
	}
	uid := e.platform.OwnerUID(proto, src, dst)
	e.mu.Lock()
	e.conns[conn] = uid
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.conns, conn)
		e.mu.Unlock()
	}()
	r := e.routes.Load()
	m := r.room(uid)
	if m == nil || m.Kind == RoomBlock {
		if m != nil {
			e.flow(uid, e.hostOf(r, dst), m.ID, true)
		}
		return
	}
	if dst.Port() == 53 {
		e.serveDNS(conn, udp, uid, r, m)
		return
	}
	if dst.Addr() == trapAddr {
		e.trap(conn, udp)
		return
	}
	if !dst.Addr().Is4() || m.group == nil && m.Kind != RoomDirect {
		return
	}
	// 10.77.0.2 is this engine itself, and private networks are not on the other side of a tunnel
	if a := dst.Addr(); m.Kind != RoomDirect && (a.IsPrivate() || a.IsLinkLocalUnicast()) {
		return
	}
	host := r.dns.name(dst.Addr())
	if host != "" && r.filter.blocked(host) {
		e.flow(uid, host, m.ID, true)
		if r.conf.Traps {
			e.trap(conn, udp)
		}
		return
	}
	if udp {
		if r.past(m, host) {
			m = pastVPN
		}
		e.relayUDP(conn, uid, r, m, dst)
	} else {
		e.relayTCP(conn, uid, r, m, dst, host)
	}
}

// pastVPN is where the Russian sites of the other rooms go.
var pastVPN = &room{Room: Room{ID: RoomDirect, Kind: RoomDirect}}

// past says whether a site is reached without the VPN. A chain is for hiding, so it lets nothing past.
func (r *routes) past(m *room, host string) bool {
	return r.conf.Local && m.Kind == RoomVPN && isRussian(host)
}

func (e *Engine) hostOf(r *routes, dst netip.AddrPort) string {
	if h := r.dns.name(dst.Addr()); h != "" {
		return h
	}
	return dst.Addr().String()
}

func (e *Engine) relayTCP(conn net.Conn, uid int, r *routes, m *room, dst netip.AddrPort, host string) {
	first := make([]byte, 0, 2048)
	if host == "" && dst.Port() == 443 {
		// an app with a resolver of its own: the name is in the first message
		first = first[:cap(first)]
		_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
		n, err := conn.Read(first)
		_ = conn.SetReadDeadline(time.Time{})
		if err != nil {
			return
		}
		first = first[:n]
		if h, err := ptls.SniffTLS(first); err == nil {
			host = strings.ToLower(h.Domain())
		}
		if host != "" && r.filter.blocked(host) {
			e.flow(uid, host, m.ID, true)
			return
		}
	}
	if r.past(m, host) {
		m = pastVPN
	}
	ctx, cancel := context.WithTimeout(e.ctx, 15*time.Second)
	defer cancel()
	var out net.Conn
	var via *active
	var err error
	if m.Kind == RoomDirect {
		out, err = directLink{}.DialTCP(ctx, dst)
	} else {
		out, via, err = m.group.openTCP(ctx, dst, m.Noise)
	}
	if err != nil {
		return
	}
	defer out.Close()
	if host == "" {
		host = dst.Addr().String()
	}
	fc := e.flow(uid, host, m.ID, false)
	up, down := e.meters(fc, via)
	stop := context.AfterFunc(e.ctx, func() { out.Close(); conn.Close() })
	defer stop()
	if len(first) > 0 {
		if _, err := out.Write(first); err != nil {
			return
		}
		up(int64(len(first)))
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		pipe(conn, out, down)
		// the app waits for this end, many answers are over only then
		conn.Close()
	}()
	if pipe(out, conn, up) != nil {
		out.Close()
	} else if cw, ok := out.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	} else {
		// the end can't be passed on, but the answer may still be on its way
		time.AfterFunc(2*time.Minute, func() { out.Close() })
	}
	<-done
}

func (e *Engine) meters(fc *counters, via *active) (up, down func(int64)) {
	up = func(n int64) {
		fc.up.Add(n)
		e.total.up.Add(n)
		if via != nil {
			via.up.Add(n)
		}
	}
	down = func(n int64) {
		fc.down.Add(n)
		e.total.down.Add(n)
		if via != nil {
			via.down.Add(n)
		}
	}
	return
}

// pipe copies until the end of from. The pieces go through as they are where both sides know how.
func pipe(to, from net.Conn, meter func(int64)) error {
	r, w := buf.NewReader(from), buf.NewWriter(to)
	for {
		mb, err := r.ReadMultiBuffer()
		if !mb.IsEmpty() {
			n := int64(mb.Len())
			if werr := w.WriteMultiBuffer(mb); werr != nil {
				return werr
			}
			meter(n)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func (e *Engine) relayUDP(conn net.Conn, uid int, r *routes, m *room, dst netip.AddrPort) {
	ctx, cancel := context.WithTimeout(e.ctx, 10*time.Second)
	defer cancel()
	var out net.PacketConn
	var via *active
	var err error
	if m.Kind == RoomDirect {
		out, err = directLink{}.DialUDP(ctx)
	} else if m.group.quic(dst) {
		return
	} else {
		out, via, err = m.group.openUDP(ctx, dst, m.Noise)
	}
	if err != nil {
		return
	}
	defer out.Close()
	up, down := e.meters(e.flow(uid, e.hostOf(r, dst), m.ID, false), via)
	in, ok := conn.(buf.Reader)
	back, ok2 := conn.(buf.Writer)
	if !ok || !ok2 {
		return
	}
	idle := 2 * time.Minute
	timer := time.AfterFunc(idle, func() { conn.Close(); out.Close() })
	defer timer.Stop()
	stop := context.AfterFunc(e.ctx, func() { conn.Close(); out.Close() })
	defer stop()
	go func() {
		defer conn.Close()
		p := make([]byte, 65535)
		for {
			n, from, err := out.ReadFrom(p)
			if err != nil {
				return
			}
			timer.Reset(idle)
			b := buf.NewWithSize(int32(n))
			b.Write(p[:n])
			if u, ok := from.(*net.UDPAddr); ok {
				d := xnet.UDPDestination(xnet.IPAddress(u.AddrPort().Addr().Unmap().AsSlice()), xnet.Port(u.Port))
				b.UDP = &d
			}
			if back.WriteMultiBuffer(buf.MultiBuffer{b}) != nil {
				return
			}
			down(int64(n))
		}
	}()
	for {
		mb, err := in.ReadMultiBuffer()
		for _, b := range mb {
			to := dst
			if b.UDP != nil {
				if ip, ok := netip.AddrFromSlice(b.UDP.Address.IP()); ok {
					to = netip.AddrPortFrom(ip.Unmap(), uint16(b.UDP.Port))
				}
			}
			if to.Addr().Is4() && (m.Kind == RoomDirect || !to.Addr().IsPrivate()) {
				if n, err := out.WriteTo(b.Bytes(), net.UDPAddrFromAddrPort(to)); err == nil {
					up(int64(n))
				}
			}
			b.Release()
		}
		if err != nil {
			return
		}
		timer.Reset(idle)
	}
}

func (e *Engine) serveDNS(conn net.Conn, udp bool, uid int, r *routes, m *room) {
	var g *group
	if m.Kind != RoomDirect {
		if g = m.group; g == nil {
			return
		}
	}
	reply := func(q []byte) []byte {
		b, name, blocked := r.dns.answer(e.ctx, g, q, r.filter.blocked)
		if blocked {
			e.flow(uid, name, m.ID, true)
		}
		return b
	}
	if !udp {
		for {
			q, err := readFrame(conn)
			if err != nil {
				return
			}
			b := reply(q)
			if b == nil || len(b) > 65535 {
				return
			}
			if _, err := conn.Write(append([]byte{byte(len(b) >> 8), byte(len(b))}, b...)); err != nil {
				return
			}
		}
	}
	in, ok := conn.(buf.Reader)
	back, ok2 := conn.(buf.Writer)
	if !ok || !ok2 {
		return
	}
	timer := time.AfterFunc(20*time.Second, func() { conn.Close() })
	defer timer.Stop()
	for {
		mb, err := in.ReadMultiBuffer()
		for _, q := range mb {
			query := append([]byte(nil), q.Bytes()...)
			to := q.UDP
			q.Release()
			go func() {
				if b := reply(query); b != nil {
					p := buf.NewWithSize(int32(len(b)))
					p.Write(b)
					p.UDP = to
					_ = back.WriteMultiBuffer(buf.MultiBuffer{p})
				}
			}()
		}
		if err != nil {
			return
		}
		timer.Reset(20 * time.Second)
	}
}

func addrPort(a net.Addr) (netip.AddrPort, bool) {
	switch a := a.(type) {
	case *net.TCPAddr:
		p := a.AddrPort()
		return netip.AddrPortFrom(p.Addr().Unmap(), p.Port()), true
	case *net.UDPAddr:
		p := a.AddrPort()
		return netip.AddrPortFrom(p.Addr().Unmap(), p.Port()), true
	}
	return netip.AddrPort{}, false
}

// State describes the rooms and the traffic.
func (e *Engine) State() string {
	r := e.routes.Load()
	rooms := map[string]any{}
	for id, m := range r.rooms {
		switch {
		case m.err != "":
			rooms[id] = linkState{State: "fail", Error: m.err}
		case m.group != nil:
			rooms[id] = m.group.state()
		default:
			rooms[id] = linkState{State: "on"}
		}
	}
	listed := false
	for _, g := range r.groups {
		listed = listed || g.listed.Load()
	}
	b, _ := json.Marshal(map[string]any{"whitelist": listed, "rooms": rooms, "up": e.total.up.Load(), "down": e.total.down.Load(), "open": e.open.Load(), "spare": r.dns.spare()})
	return string(b)
}

// Flows lists who talked to whom, the last one first. It exists in memory only.
func (e *Engine) Flows() string {
	e.mu.Lock()
	l := make([]Flow, 0, len(e.flows))
	for _, f := range e.flows {
		c := *f
		c.Up, c.Down = f.c.up.Load(), f.c.down.Load()
		l = append(l, c)
	}
	e.mu.Unlock()
	sort.Slice(l, func(i, j int) bool { return l[i].Last > l[j].Last })
	b, _ := json.Marshal(l)
	return string(b)
}

func (e *Engine) ClearFlows() {
	e.mu.Lock()
	clear(e.flows)
	e.mu.Unlock()
}
