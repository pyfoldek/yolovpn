package server

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/amnezia-vpn/amneziawg-go/v3/device"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/serial"
	xcore "github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/proxy"
	"github.com/xtls/xray-core/proxy/vless"
	"google.golang.org/protobuf/proto"
	"yolovpn/core"
)

const (
	inboundTag = "reality"
	// a phone may be in a lift, or asleep
	patience    = 5 * time.Minute
	streamsMost = 4096
	portsMost   = 2048
	doorMost    = 8 // times as much for the door, it is many phones
)

func init() { core.HeldMost = 256 << 20 }

var closedNets = func() (out []netip.Prefix) {
	for _, p := range Private {
		out = append(out, netip.MustParsePrefix(p))
	}
	return
}()

func open(a netip.AddrPort) bool {
	return a.Addr().Is4() && a.Port() != 0 && a.Port() != mail && !slices.ContainsFunc(closedNets, func(p netip.Prefix) bool { return p.Contains(a.Addr()) })
}

// Hub is the session on the side of the server: it holds the connections to the world while the phone changes its ways.
type Hub struct {
	Xray *xcore.Instance

	conf    *Config
	bridges map[string]*xcore.Instance
	dev     *device.Device
	save    func() error
	mu      sync.Mutex // of the clients
	tokens  map[[32]byte]string
	door    string           // its address, does not change while the server runs
	joins   []time.Time      // of the last minute
	past    map[string]int64 // bytes of a client at the last look
	smu     sync.Mutex
	streams map[streamKey]*remote
	count   map[string]int
	umu     sync.Mutex
	ports   map[portKey]*port
	pcount  map[string]int
}

type streamKey struct {
	client string
	id     [16]byte
}

type remote struct {
	*core.Stream
	mu    sync.Mutex
	timer *time.Timer
}

func NewHub(c *Config, d *device.Device, save func() error) *Hub {
	if c.Bridges == nil {
		c.Bridges = map[string]*Bridge{}
	}
	h := &Hub{bridges: map[string]*xcore.Instance{}, conf: c, dev: d, save: save, past: map[string]int64{}, streams: map[streamKey]*remote{}, count: map[string]int{},
		ports: map[portKey]*port{}, pcount: map[string]int{}}
	if len(c.Clients) > 0 && !slices.ContainsFunc(c.Clients, func(k Client) bool { return k.Owner }) && !c.Clients[0].Guest {
		c.Clients[0].Owner = true
	}
	for _, k := range c.Clients {
		if k.Door {
			h.door = k.Address
		}
	}
	h.refresh()
	return h
}

func (h *Hub) most(who string, n int) int {
	if who == h.door {
		return n * doorMost
	}
	return n
}

func (h *Hub) refresh() {
	h.tokens = map[[32]byte]string{}
	for _, k := range h.conf.Clients {
		if k.Open() && !k.Joined {
			h.tokens[core.SessionToken(k.Preshared)] = k.Address
		}
	}
}

// client returns the address of the one that a token belongs to.
func (h *Hub) client(token [32]byte) (address string, owner bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	address = h.tokens[token]
	for _, k := range h.conf.Clients {
		if k.Address == address {
			owner = k.Owner
		}
	}
	return
}

func (h *Hub) Serve(l net.Listener) {
	for {
		c, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(50 * time.Millisecond)
			continue
		}
		go h.serve(c)
	}
}

func (h *Hub) serve(c net.Conn) {
	_ = c.SetDeadline(time.Now().Add(15 * time.Second))
	r := bufio.NewReaderSize(c, 16<<10)
	m, err := core.ReadHello(r)
	if err != nil {
		_ = c.Close()
		return
	}
	answer := func(status byte, got, used uint64) bool {
		_, err := c.Write(core.Reply(status, got, used))
		return err == nil
	}
	who, owner := h.client(m.Token)
	if who == "" {
		answer(core.StatusDenied, 0, 0)
		_ = c.Close()
		return
	}
	switch m.Kind {
	case core.HelloProbe:
		var caps uint64
		if owner {
			caps = 1
		}
		answer(core.StatusOK, caps, 0)
		// the client closes it when it has read the answer
		_, _ = r.ReadByte()
		_ = c.Close()
	case core.HelloNoise:
		if answer(core.StatusOK, 0, 0) {
			_ = c.SetDeadline(time.Now().Add(time.Hour))
			core.ServeNoise(c, r)
		}
		_ = c.Close()
	case core.HelloAdmin:
		if answer(core.StatusOK, 0, 0) {
			if b, err := core.ReadBlock(r); err == nil {
				_ = c.SetDeadline(time.Now().Add(time.Minute))
				_ = core.WriteBlock(c, h.request(who, owner, b))
				_, _ = r.ReadByte()
			}
		}
		_ = c.Close()
	case core.HelloOpen, core.HelloJoin:
		s, fresh, status := h.stream(who, m)
		if s == nil {
			answer(status, 0, 0)
			_ = c.Close()
			return
		}
		got, used := s.Position()
		if !answer(core.StatusOK, got, used) {
			_ = c.Close()
			if fresh {
				s.Kill()
			}
			return
		}
		_ = c.SetDeadline(time.Time{})
		if t, ok := c.(*net.TCPConn); ok {
			_ = t.SetKeepAliveConfig(net.KeepAliveConfig{Enable: true, Idle: 2 * time.Minute, Interval: 30 * time.Second, Count: 4})
		}
		s.wait(false)
		s.Attach(c, r, m.Got, m.Used)
		if fresh {
			go pump(s, m.To)
		}
	default:
		_ = c.Close()
	}
}

// wait gives the phone some time to come back, or stops the clock.
func (s *remote) wait(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if on {
		s.timer = time.AfterFunc(patience, s.Kill)
	}
}

func (h *Hub) stream(who string, m *core.Hello) (s *remote, fresh bool, status byte) {
	k := streamKey{who, m.ID}
	h.smu.Lock()
	defer h.smu.Unlock()
	if s := h.streams[k]; s != nil {
		return s, false, core.StatusOK
	}
	if m.Kind == core.HelloJoin {
		return nil, false, core.StatusGone
	}
	if !open(m.To) || h.count[who] >= h.most(who, streamsMost) {
		return nil, false, core.StatusDenied
	}
	s = new(remote)
	s.Stream = core.NewStream(m.Noise, func() { s.wait(true) }, func() {
		s.wait(false)
		h.smu.Lock()
		defer h.smu.Unlock()
		if h.streams[k] == s {
			delete(h.streams, k)
			if h.count[who]--; h.count[who] <= 0 {
				delete(h.count, who)
			}
		}
	})
	h.streams[k] = s
	h.count[who]++
	return s, true, core.StatusOK
}

// pump joins a stream with the site it is for.
func pump(s *remote, to netip.AddrPort) {
	d := net.Dialer{Timeout: 12 * time.Second}
	c, err := d.Dial("tcp4", to.String())
	if err != nil {
		s.Kill()
		return
	}
	defer c.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := io.Copy(only{c}, s.Stream); err != nil {
			_ = c.Close()
			return
		}
		_ = c.(*net.TCPConn).CloseWrite()
	}()
	if _, err := io.Copy(s.Stream, onlyReader{c}); err != nil {
		s.Kill()
	} else {
		_ = s.CloseWrite()
	}
	<-done
	_ = s.Close()
}

// without the shortcuts of TCPConn, which are of no use here
type only struct{ io.Writer }
type onlyReader struct{ io.Reader }

// --- datagrams

type portKey struct {
	client string
	id     [8]byte
}

type way struct {
	at   *net.UDPAddr
	seen time.Time
}

type port struct {
	conn  *net.UDPConn
	seen  core.Seen
	n     atomic.Uint32
	last  atomic.Int64
	mu    sync.Mutex
	ways  map[netip.AddrPort]way
	now   netip.AddrPort
	twice bool
}

func (h *Hub) ServeUDP(u *net.UDPConn) {
	ids := map[[8]byte]string{} // who an id belongs to; only this goroutine uses it
	cleaned := time.Now()
	b := make([]byte, 65535)
	for {
		n, from, err := u.ReadFromUDPAddrPort(b)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		if time.Since(cleaned) > time.Minute {
			cleaned = time.Now()
			h.umu.Lock()
			for id, who := range ids {
				if h.ports[portKey{who, id}] == nil {
					delete(ids, id)
				}
			}
			h.umu.Unlock()
		}
		kind := b[0]
		if n < core.DatagramHead {
			continue
		}
		id := [8]byte(b[1:9])
		number, to := binary.BigEndian.Uint32(b[9:]), core.ReadAddr(b[13:])
		body := b[core.DatagramHead:n]
		who := ids[id]
		switch kind &^ core.DatagramTwice {
		case core.DatagramFirst:
			if len(body) < 32 {
				continue
			}
			w, _ := h.client([32]byte(body))
			if w == "" || who != "" && who != w {
				continue
			}
			who = w
			body = body[32:]
		case core.DatagramSend:
		default:
			continue
		}
		var p *port
		if who != "" {
			p = h.port(u, portKey{who, id}, kind&^core.DatagramTwice == core.DatagramFirst)
		}
		if p == nil {
			delete(ids, id)
			_, _ = u.WriteToUDPAddrPort(append([]byte{core.DatagramWho}, id[:]...), from)
			continue
		}
		if ids[id] = who; kind&^core.DatagramTwice == core.DatagramFirst {
			_, _ = u.WriteToUDPAddrPort(append([]byte{core.DatagramHere}, id[:]...), from)
		}
		now := time.Now()
		p.last.Store(now.UnixNano())
		p.mu.Lock()
		p.ways[from] = way{net.UDPAddrFromAddrPort(from), now}
		p.now, p.twice = from, kind&core.DatagramTwice != 0
		p.mu.Unlock()
		if p.seen.Again(number) || !open(to) {
			continue
		}
		_, _ = p.conn.WriteToUDPAddrPort(body, to)
	}
}

func (h *Hub) port(u *net.UDPConn, k portKey, make_ bool) *port {
	h.umu.Lock()
	defer h.umu.Unlock()
	if p := h.ports[k]; p != nil || !make_ {
		return p
	}
	if h.pcount[k.client] >= h.most(k.client, portsMost) {
		return nil
	}
	c, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return nil
	}
	p := &port{conn: c, ways: map[netip.AddrPort]way{}}
	p.last.Store(time.Now().UnixNano())
	h.ports[k] = p
	h.pcount[k.client]++
	go func() {
		defer func() {
			_ = c.Close()
			h.umu.Lock()
			delete(h.ports, k)
			if h.pcount[k.client]--; h.pcount[k.client] <= 0 {
				delete(h.pcount, k.client)
			}
			h.umu.Unlock()
		}()
		b := make([]byte, 65535)
		for {
			_ = c.SetReadDeadline(time.Now().Add(time.Minute))
			n, from, err := c.ReadFromUDPAddrPort(b[core.DatagramHead:])
			if err != nil {
				var t net.Error
				if errors.As(err, &t) && t.Timeout() && time.Since(time.Unix(0, p.last.Load())) < 3*time.Minute {
					continue
				}
				if errors.As(err, &t) && !t.Timeout() && !errors.Is(err, net.ErrClosed) {
					// one closed port of the others is not the end of this one
					time.Sleep(10 * time.Millisecond)
					if time.Since(time.Unix(0, p.last.Load())) < 3*time.Minute {
						continue
					}
				}
				return
			}
			b[0] = core.DatagramBack
			copy(b[1:], k.id[:])
			binary.BigEndian.PutUint32(b[9:], p.n.Add(1))
			core.AppendAddr(b[13:13], from)
			p.mu.Lock()
			to := []netip.AddrPort{p.now}
			for a, w := range p.ways {
				if time.Since(w.seen) > 30*time.Second {
					delete(p.ways, a)
				} else if p.twice && a != p.now && time.Since(w.seen) < 3*time.Second {
					to = append(to, a)
				}
			}
			p.mu.Unlock()
			for _, a := range to {
				_, _ = u.WriteToUDPAddrPort(b[:core.DatagramHead+n], a)
			}
		}
	}()
	return p
}

// --- guests

// GuestInfo is what the owner sees of a guest.
type GuestInfo struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Until int64  `json:"until"`
	Limit int64  `json:"limit"`
	Used  int64  `json:"used"`
	Open  bool   `json:"open"`
}

// request answers a client. All that a guest may ask for are its own bridges, and a phone at the door for keys.
func (h *Hub) request(who string, owner bool, b []byte) []byte {
	var q struct {
		Op, Key string
		All     bool
	}
	if json.Unmarshal(b, &q) == nil && q.Op == "bridges" {
		h.mu.Lock()
		defer h.mu.Unlock()
		l := []core.LinkConf{}
		for i := range h.conf.Clients {
			if k := &h.conf.Clients[i]; k.Address == who {
				l = h.conf.links(k)
				if !q.All {
					// an app that does not know the other protocols
					l = slices.DeleteFunc(l, func(l core.LinkConf) bool { return l.Kind != "bridge" })
				}
			}
		}
		return must(map[string]any{"bridges": l})
	}
	if q.Op == "join" && who != "" && who == h.door {
		h.mu.Lock()
		defer h.mu.Unlock()
		l, err := h.join(q.Key)
		if err != nil {
			return must(map[string]any{"error": err.Error()})
		}
		for i := range h.conf.Clients {
			if k := &h.conf.Clients[i]; k.Door {
				l = append(l, h.conf.links(k)...)
			}
		}
		return must(map[string]any{"bridges": l})
	}
	if !owner {
		return must(map[string]any{"error": "это может только владелец"})
	}
	return h.admin(b)
}

func (h *Hub) admin(request []byte) []byte {
	var q struct {
		Op, Name, ID string
		Days         int
		GB           float64
		Bridge       bridgeRequest
	}
	out := map[string]any{}
	err := json.Unmarshal(request, &q)
	if err == nil && q.Op == "bridge" {
		note, err := h.bridge(q.Bridge)
		if err != nil {
			out["error"] = err.Error()
		}
		out["note"] = note
		b, _ := json.Marshal(out)
		return b
	}
	if err == nil {
		h.mu.Lock()
		h.measure()
		switch q.Op {
		case "list":
		case "add":
			var link string
			if link, err = h.invite(q.Name, q.Days, int64(q.GB*(1<<30))); err == nil {
				out["link"] = link
			}
		case "unbridge":
			h.unbridge(q.Bridge.Kind)
			err = h.save()
		case "remove":
			err = h.remove(q.ID)
		default:
			err = errors.New("неизвестная просьба")
		}
		guests := []GuestInfo{}
		for _, k := range h.conf.Clients {
			if k.Guest {
				guests = append(guests, GuestInfo{k.Address, k.Name, k.Until, k.Limit, k.Used, k.Open()})
			}
		}
		out["guests"] = guests
		h.mu.Unlock()
	}
	if err != nil {
		out["error"] = err.Error()
	}
	b, _ := json.Marshal(out)
	return b
}

func (h *Hub) invite(name string, days int, limit int64) (string, error) {
	if name = strings.TrimSpace(name); name == "" {
		name = "Гость"
	}
	if r := []rune(name); len(r) > 40 {
		name = string(r[:40])
	}
	if days < 0 || days > 3650 || limit < 0 {
		return "", errors.New("неверный срок или лимит")
	}
	s, err := h.conf.AddClient(name)
	if err != nil {
		return "", err
	}
	k := &h.conf.Clients[len(h.conf.Clients)-1]
	k.Guest, k.Limit = true, limit
	if days > 0 {
		k.Until = time.Now().Add(time.Duration(days) * 24 * time.Hour).Unix()
	}
	if err = h.save(); err == nil {
		err = h.admit(k)
	}
	if err != nil {
		h.expel(k)
		h.conf.Clients = h.conf.Clients[:len(h.conf.Clients)-1]
		_ = h.save()
		return "", err
	}
	h.refresh()
	s.Links = append(s.Links, h.conf.links(k)...)
	return core.Bundle([]core.Server{*s})
}

func (h *Hub) remove(id string) error {
	i := slices.IndexFunc(h.conf.Clients, func(k Client) bool { return k.Guest && k.Address == id })
	if i < 0 {
		return errors.New("такого гостя нет")
	}
	k := h.conf.Clients[i]
	h.expel(&k)
	h.conf.Clients = slices.Delete(h.conf.Clients, i, i+1)
	delete(h.past, id)
	h.refresh()
	return h.save()
}

// users are the lists of all the Xrays that let clients in, with what the client is to each of them.
func (h *Hub) users(k *Client) map[proxy.UserManager]proto.Message {
	out := map[proxy.UserManager]proto.Message{}
	add := func(i *xcore.Instance, account proto.Message) {
		x, err := i.Inbound.GetHandler(context.Background(), inboundTag)
		if err != nil {
			return
		}
		if u, ok := x.Proxy.(proxy.UserManager); ok {
			out[u] = account
		}
	}
	if h.Xray != nil && !k.Joined {
		add(h.Xray, &vless.Account{Id: k.UUID, Flow: "xtls-rprx-vision"})
	}
	for kind, x := range h.bridges {
		if b := h.conf.Bridges[kind]; b != nil && b.fits(k) {
			add(x, b.account(k))
		}
	}
	return out
}

// admit lets a client in while everything runs on.
func (h *Hub) admit(k *Client) error {
	if err := h.dev.IpcSet(k.peer()); err != nil {
		return err
	}
	for u, account := range h.users(k) {
		m, err := (&protocol.User{Email: k.Address, Account: serial.ToTypedMessage(account)}).ToMemoryUser()
		if err != nil {
			return err
		}
		if err = u.AddUser(context.Background(), m); err != nil {
			return err
		}
	}
	return nil
}

// expel closes everything that a client has open.
func (h *Hub) expel(k *Client) {
	_ = h.dev.IpcSet(fmt.Sprintf("public_key=%s\nremove=true\n", hexed(k.PublicKey)))
	for u := range h.users(k) {
		_ = u.RemoveUser(context.Background(), k.Address)
	}
	h.smu.Lock()
	var l []*remote
	for q, s := range h.streams {
		if q.client == k.Address {
			l = append(l, s)
		}
	}
	h.smu.Unlock()
	for _, s := range l {
		s.Kill()
	}
	h.umu.Lock()
	for q, p := range h.ports {
		if q.client == k.Address {
			_ = p.conn.Close()
		}
	}
	h.umu.Unlock()
}

// measure adds what the guests have used since the last look. It returns whether anything has changed.
func (h *Hub) measure() bool {
	now := map[string]int64{}
	if s, err := h.dev.IpcGet(); err == nil {
		key := ""
		for _, l := range strings.Split(s, "\n") {
			name, v, _ := strings.Cut(l, "=")
			switch name {
			case "public_key":
				key = v
			case "rx_bytes", "tx_bytes":
				n, _ := strconv.ParseInt(v, 10, 64)
				now[key] += n
			}
		}
	}
	changed := false
	for i := range h.conf.Clients {
		k := &h.conf.Clients[i]
		if !k.Guest {
			continue
		}
		b, _ := hex.DecodeString(hexed(k.PublicKey))
		n := now[hex.EncodeToString(b)]
		for _, x := range append(slices.Collect(maps.Values(h.bridges)), h.Xray) {
			if x == nil || x.Stats == nil {
				continue
			}
			for _, way := range []string{"uplink", "downlink"} {
				if c := x.Stats.GetCounter("user>>>" + k.Address + ">>>traffic>>>" + way); c != nil {
					n += c.Value()
				}
			}
		}
		if d := n - h.past[k.Address]; d > 0 {
			k.Used += d
			changed = true
		}
		h.past[k.Address] = n
	}
	return changed
}

// Watch shows the guests out when their time or traffic is over.
func (h *Hub) Watch() {
	in := map[string]bool{}
	for range time.Tick(20 * time.Second) {
		h.mu.Lock()
		changed := h.measure()
		for i := range h.conf.Clients {
			k := &h.conf.Clients[i]
			if !k.Guest {
				continue
			}
			if k.Open() {
				in[k.Address] = true
			} else if v, ok := in[k.Address]; v || !ok {
				in[k.Address] = false
				h.expel(k)
				h.refresh()
			}
		}
		if changed {
			_ = h.save()
		}
		h.mu.Unlock()
	}
}
