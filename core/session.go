package core

import (
	"bufio"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"maps"
	mrand "math/rand/v2"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/transport/internet"
)

// The session is what the app and a server of its own speak inside of any tunnel. A server listens for it on its own
// address in the tunnel, so nobody outside can reach it.

// SessionAt is where a server of YoloVPN listens inside of its tunnels.
var SessionAt = netip.MustParseAddrPort("10.77.0.1:7070")

var sessionNet = netip.MustParsePrefix("10.77.0.0/16")

const (
	HelloOpen byte = iota + 1
	HelloJoin
	HelloProbe
	HelloAdmin
	HelloNoise
)

const (
	StatusOK byte = iota
	StatusGone
	StatusDenied
)

const helloSize = 1 + 1 + 1 + 32 + 16 + 4 + 2 + 8 + 8

// Hello is the first thing on every carrier.
type Hello struct {
	Kind      byte
	Noise     bool
	Token     [32]byte
	ID        [16]byte
	To        netip.AddrPort
	Got, Used uint64
}

func (h *Hello) Bytes() []byte {
	b := make([]byte, 0, helloSize)
	b = append(b, 1, h.Kind, 0)
	if h.Noise {
		b[2] = 1
	}
	b = append(append(b, h.Token[:]...), h.ID[:]...)
	ip := [4]byte{}
	if h.To.Addr().Is4() {
		ip = h.To.Addr().As4()
	}
	b = append(b, ip[:]...)
	b = binary.BigEndian.AppendUint16(b, h.To.Port())
	return binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint64(b, h.Got), h.Used)
}

func ReadHello(r io.Reader) (*Hello, error) {
	var b [helloSize]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return nil, err
	}
	if b[0] != 1 {
		return nil, errFrame
	}
	h := &Hello{Kind: b[1], Noise: b[2]&1 != 0}
	copy(h.Token[:], b[3:])
	copy(h.ID[:], b[35:])
	h.To = netip.AddrPortFrom(netip.AddrFrom4([4]byte(b[51:55])), binary.BigEndian.Uint16(b[55:]))
	h.Got, h.Used = binary.BigEndian.Uint64(b[57:]), binary.BigEndian.Uint64(b[65:])
	return h, nil
}

// Reply is the answer to a Hello.
func Reply(status byte, got, used uint64) []byte {
	return binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint64([]byte{status}, got), used)
}

func readReply(r io.Reader) (got, used uint64, err error) {
	var b [17]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return 0, 0, err
	}
	switch b[0] {
	case StatusOK:
		return binary.BigEndian.Uint64(b[1:]), binary.BigEndian.Uint64(b[9:]), nil
	case StatusGone:
		return 0, 0, errGone
	}
	return 0, 0, errReset
}

// SessionToken is what a client shows inside of the tunnel. It comes from a key that only the two sides have.
func SessionToken(preshared string) [32]byte {
	return sha256.Sum256([]byte("yolo session 1 " + strings.TrimSpace(preshared)))
}

// token is set for servers that this app has installed: only they are asked for a session.
func (s *Server) token() ([32]byte, bool) {
	if s.Token != "" {
		return SessionToken(s.Token), true
	}
	for _, l := range s.Links {
		if l.AWG == nil || l.AWG.Preshared == "" {
			continue
		}
		for _, a := range l.AWG.Addresses {
			a, _, _ = strings.Cut(a, "/")
			if ip, err := netip.ParseAddr(a); err == nil && sessionNet.Contains(ip) {
				return SessionToken(l.AWG.Preshared), true
			}
		}
	}
	return [32]byte{}, false
}

// known are the servers that have answered for a session before.
var known sync.Map

const (
	sessionYes   = 1
	sessionOwner = 2
)

// greet says hello and waits for the answer.
func greet(ctx context.Context, l Link, h *Hello, limit time.Duration) (net.Conn, *bufio.Reader, uint64, uint64, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	c, err := l.DialTCP(ctx, SessionAt)
	if err != nil {
		return nil, nil, 0, 0, err
	}
	r := bufio.NewReaderSize(c, chunkSize)
	var got, used uint64
	err = withTimeout(ctx, limit, c, func() error {
		if _, err := c.Write(h.Bytes()); err != nil {
			return err
		}
		var err error
		got, used, err = readReply(r)
		return err
	})
	if err != nil {
		_ = c.Close()
		return nil, nil, 0, 0, err
	}
	return c, r, got, used, nil
}

// detect finds out whether the server at the other end of a link has the session.
func (g *group) detect(a *active) {
	t, ok := a.server.token()
	if !ok {
		return
	}
	if v, ok := known.Load(a.server.ID); ok {
		a.session.Store(v.(int32))
	}
	for _, pause := range []time.Duration{0, time.Second, 5 * time.Second, 20 * time.Second} {
		select {
		case <-time.After(pause):
		case <-g.ctx.Done():
			return
		}
		if g.cur.Load() != a {
			return
		}
		c, _, caps, _, err := greet(g.ctx, a, &Hello{Kind: HelloProbe, Token: t}, a.patience(6*time.Second))
		if err == nil {
			_ = c.Close()
			v := int32(sessionYes)
			if caps&1 != 0 {
				v |= sessionOwner
			}
			known.Store(a.server.ID, v)
			a.session.Store(v)
			g.changed()
			return
		}
	}
	known.Delete(a.server.ID)
	a.session.Store(0)
	g.changed()
}

// openTCP opens a connection for an app. If the server has the session it outlives the tunnel it was opened in.
func (g *group) openTCP(ctx context.Context, to netip.AddrPort, noise bool) (net.Conn, *active, error) {
	a, err := g.wait(ctx)
	if err != nil {
		return nil, nil, err
	}
	if noise {
		g.noisy()
	}
	if a.session.Load() != 0 {
		if s, err := g.openStream(ctx, a, to, noise); err == nil {
			return s, nil, nil
		}
	}
	return g.dialTCP(ctx, to)
}

func (g *group) openStream(ctx context.Context, a *active, to netip.AddrPort, noise bool) (*Stream, error) {
	t, ok := a.server.token()
	if !ok {
		return nil, errNoRoute
	}
	slow := time.AfterFunc(3*time.Second, g.check)
	c, err := a.DialTCP(ctx, SessionAt)
	slow.Stop()
	if err != nil {
		return nil, err
	}
	h := &Hello{Kind: HelloOpen, Token: t, To: to, Noise: noise}
	_, _ = rand.Read(h.ID[:])
	var s *Stream
	s = NewStream(noise, func() { go g.revive(s, h, a.server.ID) }, func() { g.forget(s) })
	var extra atomic.Int64
	more := func() {
		// not more often than every ten seconds
		now := time.Now().Unix()
		if last := extra.Load(); now-last < 10 || !extra.CompareAndSwap(last, now) {
			return
		}
		g.addSecond(s, h, a.server)
	}
	s.onStall = func(age time.Duration) {
		if age > 1500*time.Millisecond {
			g.check()
		}
		more()
	}
	s.onBusy = func() {
		if g.twin.Load() == twinSum {
			more()
		}
	}
	g.mu.Lock()
	g.streams[s] = struct{}{}
	g.mu.Unlock()
	if _, err := c.Write(h.Bytes()); err != nil {
		_ = c.Close()
		s.kill(err, false)
		return nil, err
	}
	s.attach(&carrier{conn: c, link: a, greet: readReply})
	return s, nil
}

func (g *group) forget(s *Stream) {
	g.mu.Lock()
	delete(g.streams, s)
	g.mu.Unlock()
}

// hello is the way back into a stream.
func (s *Stream) hello(first *Hello) *Hello {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := *first
	h.Got, h.Used = s.got, s.used
	if s.greeted {
		h.Kind = HelloJoin
	}
	return &h
}

func (s *Stream) alive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err == nil
}

// revive finds a new way for a stream that has lost all of its own.
func (g *group) revive(s *Stream, first *Hello, server string) {
	ctx, cancel := context.WithTimeout(g.ctx, 4*time.Minute)
	defer cancel()
	pause := 150 * time.Millisecond
	for s.alive() {
		a, err := g.wait(ctx)
		if err != nil {
			break
		}
		if a.server.ID != server {
			break
		}
		c, r, got, used, err := greet(ctx, a, s.hello(first), a.patience(6*time.Second))
		if err == nil {
			s.mu.Lock()
			s.greeted = true
			s.acked(got, used)
			s.mu.Unlock()
			s.attach(&carrier{conn: c, r: r, link: a})
			return
		}
		if errors.Is(err, errGone) || errors.Is(err, errReset) {
			s.kill(err, false)
			return
		}
		g.check()
		select {
		case <-time.After(pause):
		case <-ctx.Done():
		}
		pause = min(pause*2, 3*time.Second)
	}
	s.kill(errNoRoute, false)
}

// --- the second network

const (
	twinOff = iota
	twinGuard
	twinSum
)

const secondNet = "yolo-second"

// Binder is a Platform that can send a socket through the second network of the phone.
type Binder interface{ BindSecond(fd int) bool }

var bindSecond atomic.Pointer[func(fd int) bool]

// secondDialer knows the links that belong to the second network by the name of their interface.
type secondDialer struct{ internet.DefaultSystemDialer }

func (d *secondDialer) Dial(ctx context.Context, src xnet.Address, dest xnet.Destination, o *internet.SocketConfig) (net.Conn, error) {
	if o == nil || o.Interface != secondNet {
		return d.DefaultSystemDialer.Dial(ctx, src, dest, o)
	}
	if dest.Network != xnet.Network_TCP {
		return nil, errNoRoute
	}
	n := net.Dialer{Timeout: 8 * time.Second, Control: func(_, _ string, c syscall.RawConn) error {
		ok := false
		err := c.Control(func(fd uintptr) {
			if f := bindSecond.Load(); f != nil {
				ok = (*f)(int(fd))
			}
		})
		if err == nil && !ok {
			// never through the first network by mistake
			err = errNoRoute
		}
		return err
	}}
	return n.DialContext(ctx, "tcp4", dest.NetAddr())
}

func init() { internet.UseAlternativeSystemDialer(&secondDialer{}) }

// setSecond says whether there is a second network now.
func (g *group) setSecond(on bool) {
	g.mu.Lock()
	old := g.second
	g.second, g.secondOn = nil, on
	g.mu.Unlock()
	if old != nil {
		g.closeLink(old)
	}
}

func (g *group) secondFor(s *Server) *active {
	if g.twin.Load() == twinOff || g.slow() {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.secondOn || time.Now().Before(g.secondBad) {
		return nil
	}
	if g.second != nil && g.second.server.ID == s.ID {
		return g.second
	}
	for i, l := range s.Links {
		if l.Kind != "xray" {
			continue
		}
		x, err := newXray(with(l.Xray, "sockopt", map[string]any{"interface": secondNet}))
		if err != nil {
			return nil
		}
		if old := g.second; old != nil {
			go g.closeLink(old)
		}
		g.second = &active{Link: x, candidate: candidate{s, i}}
		return g.second
	}
	return nil
}

// with sets a part of the stream settings of an outbound.
func with(outbound json.RawMessage, key string, v any) json.RawMessage {
	var o map[string]any
	if json.Unmarshal(outbound, &o) != nil {
		return outbound
	}
	st, _ := o["streamSettings"].(map[string]any)
	if st == nil {
		st = map[string]any{}
	}
	st[key] = v
	o["streamSettings"] = st
	b, err := json.Marshal(o)
	if err != nil {
		return outbound
	}
	return b
}

// addSecond gives a stream a carrier in the second network.
func (g *group) addSecond(s *Stream, first *Hello, server *Server) {
	a := g.secondFor(server)
	if a == nil {
		return
	}
	s.mu.Lock()
	has := false
	for _, c := range s.carriers {
		has = has || c.link == a
	}
	ready := s.greeted && s.err == nil
	s.mu.Unlock()
	if has || !ready {
		return
	}
	go func() {
		c, r, got, used, err := greet(g.ctx, a, s.hello(first), a.patience(6*time.Second))
		if err != nil {
			if !errors.Is(err, errGone) {
				g.mu.Lock()
				g.secondBad = time.Now().Add(15 * time.Second)
				g.mu.Unlock()
			}
			return
		}
		s.mu.Lock()
		s.acked(got, used)
		s.mu.Unlock()
		n := s.attach(&carrier{conn: c, r: r, link: a})
		if n != nil && g.twin.Load() == twinGuard {
			// it only helps out: the mobile traffic costs money
			var leave func()
			leave = func() {
				s.mu.Lock()
				alone := len(s.carriers) < 2
				s.mu.Unlock()
				if alone && s.alive() {
					time.AfterFunc(10*time.Second, leave)
					return
				}
				s.drop(n)
			}
			time.AfterFunc(15*time.Second, leave)
		}
	}()
}

// closeLink ends a link and moves its streams at once.
func (g *group) closeLink(a *active) {
	g.cut(a)
	a.Close()
}

func (g *group) cut(a *active) {
	g.mu.Lock()
	l := make([]*Stream, 0, len(g.streams))
	for s := range g.streams {
		l = append(l, s)
	}
	g.mu.Unlock()
	for _, s := range l {
		s.cut(a)
	}
}

// --- noise

const noiseTail = 15 * time.Second

// noisy keeps the noise going for a while after the last use of a room that wants it.
func (g *group) noisy() {
	g.noiseUntil.Store(time.Now().Add(noiseTail).UnixNano())
	if g.noising.CompareAndSwap(false, true) {
		go func() {
			defer g.noising.Store(false)
			for g.ctx.Err() == nil && time.Now().UnixNano() < g.noiseUntil.Load() {
				if !g.noiseOnce() {
					time.Sleep(2 * time.Second)
				}
			}
		}()
	}
}

// noiseOnce exchanges junk of random sizes at random times, so that what the tunnel looks like from outside
// depends less on what is in it.
func (g *group) noiseOnce() bool {
	a := g.cur.Load()
	if a == nil || a.session.Load() == 0 {
		return false
	}
	t, _ := a.server.token()
	c, r, _, _, err := greet(g.ctx, a, &Hello{Kind: HelloNoise, Token: t}, 6*time.Second)
	if err != nil {
		return false
	}
	defer c.Close()
	go func() { _, _ = io.Copy(io.Discard, r) }()
	for g.ctx.Err() == nil && g.cur.Load() == a && time.Now().UnixNano() < g.noiseUntil.Load() {
		want := 200 + mrand.IntN(1800)
		if mrand.IntN(5) == 0 {
			want = 4000 + mrand.IntN(16000)
		}
		if writePad(c, 40+mrand.IntN(1000), want) != nil {
			return true
		}
		time.Sleep(time.Duration(min(mrand.ExpFloat64(), 5) * float64(220*time.Millisecond)))
	}
	return true
}

// ServeNoise answers junk with junk.
func ServeNoise(c net.Conn, r *bufio.Reader) {
	var h [5]byte
	for {
		if _, err := io.ReadFull(r, h[:]); err != nil || h[0] != framePad {
			return
		}
		if _, err := r.Discard(int(binary.BigEndian.Uint16(h[1:]))); err != nil {
			return
		}
		if writePad(c, int(binary.BigEndian.Uint16(h[3:])), 0) != nil {
			return
		}
	}
}

// --- the chameleon

// Lesson is what has worked in a network.
type Lesson struct {
	Kind  string `json:"kind"`
	Mask  int    `json:"mask"`
	Times int    `json:"times"`
	At    int64  `json:"at"`
}

// memory keeps the lessons: network -> server -> lesson. A network is named by a hash that the app gives.
type memory struct {
	mu      sync.Mutex
	net     string
	lessons map[string]map[string]Lesson
	weights map[string]weight // network and way -> does it freeze
}

func (m *memory) lesson(server string) (Lesson, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.lessons[m.net][server]
	if !ok || m.net == "" {
		return Lesson{}, false
	}
	// one failure may be an accident, so it is not believed for long
	ttl := time.Hour
	if l.Times > 1 {
		ttl = 24 * time.Hour
	}
	return l, time.Since(time.Unix(l.At, 0)) < ttl
}

func (m *memory) learn(server, kind string, mask int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.net == "" {
		return
	}
	if m.lessons[m.net] == nil {
		if len(m.lessons) >= 40 {
			var oldest string
			at := int64(1<<63 - 1)
			for n, l := range m.lessons {
				for _, x := range l {
					if x.At < at {
						oldest, at = n, x.At
					}
				}
			}
			delete(m.lessons, oldest)
		}
		m.lessons[m.net] = map[string]Lesson{}
	}
	l := m.lessons[m.net][server]
	if l.Kind != kind {
		l.Times = 0
	}
	m.lessons[m.net][server] = Lesson{Kind: kind, Mask: mask, Times: l.Times + 1, At: time.Now().Unix()}
}

func (m *memory) export() map[string]map[string]Lesson {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]map[string]Lesson, len(m.lessons))
	for k, v := range m.lessons {
		out[k] = maps.Clone(v)
	}
	return out
}

var masks = []string{"chrome", "firefox", "safari", "edge"}

// disguise changes how a link to a server of one's own looks. Only what the other side does not have to know is changed.
func disguise(l LinkConf, mask int) LinkConf {
	switch {
	case l.Kind == "wg":
	case l.AWG != nil:
		c := *l.AWG
		c.Params = maps.Clone(c.Params)
		if c.Params == nil {
			c.Params = map[string]string{}
		}
		c.Params["jc"] = strconv.Itoa(3 + mrand.IntN(7))
		c.Params["jmin"] = strconv.Itoa(30 + mrand.IntN(40))
		c.Params["jmax"] = strconv.Itoa(120 + mrand.IntN(500))
		l.AWG = &c
	case len(l.Xray) > 0:
		var o struct {
			Stream struct {
				Reality map[string]any `json:"realitySettings"`
			} `json:"streamSettings"`
		}
		if json.Unmarshal(l.Xray, &o) == nil && o.Stream.Reality != nil {
			o.Stream.Reality["fingerprint"] = masks[mask%len(masks)]
			l.Xray = with(l.Xray, "realitySettings", o.Stream.Reality)
		}
	}
	return l
}

// --- requests of the owner

// admin sends a request to a server and returns its answer, both are JSON.
func (g *group) admin(server, request string) (string, error) {
	a := g.cur.Load()
	need := int32(sessionOwner)
	if request == askBridges || strings.HasPrefix(request, askJoin) {
		need = sessionYes
	}
	if a == nil || a.server.ID != server || a.session.Load()&need == 0 {
		return "", errNoRoute
	}
	t, _ := a.server.token()
	c, r, _, _, err := greet(g.ctx, a, &Hello{Kind: HelloAdmin, Token: t}, a.patience(8*time.Second))
	if err != nil {
		return "", err
	}
	defer c.Close()
	var out []byte
	err = withTimeout(g.ctx, 55*time.Second, c, func() error {
		if err := WriteBlock(c, []byte(request)); err != nil {
			return err
		}
		out, err = ReadBlock(r)
		return err
	})
	return string(out), err
}

func WriteBlock(w io.Writer, b []byte) error {
	_, err := w.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...))
	return err
}

func ReadBlock(r io.Reader) ([]byte, error) {
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint32(n[:])
	if size > 1<<20 {
		return nil, errFrame
	}
	b := make([]byte, size)
	_, err := io.ReadFull(r, b)
	return b, err
}

// askJoin begins the request of a phone that has come by the door and has no keys of its own yet.
const askJoin = `{"op":"join","key":"`

// askBridges is the one request that guests may send too.
// Versions up to 0.4.1 ask without "all" and get no more than they know.
const askBridges = `{"op":"bridges","all":true}`

// Bridges asks a server for its ways through networks with a list.
// From the server that comes with the app it also gets the keys that are for this phone only.
func (e *Engine) Bridges(server string) string {
	if s := e.routes.Load().conf.server(server); s != nil && s.Token != "" {
		if out, err := joined(s, func(q string) string { return e.Guests(server, q) }); err == nil {
			return out
		}
	}
	return e.Guests(server, askBridges)
}

// joined asks for keys and completes the answer with the private one, which the server never sees. The next time it is
// the same key.
func joined(s *Server, ask func(string) string) (string, error) {
	private := ""
	for _, l := range s.Links {
		if l.Kind == "awg" && l.AWG != nil {
			private = l.AWG.PrivateKey
		}
	}
	b, err := base64.StdEncoding.DecodeString(private)
	if err != nil {
		return "", err
	}
	key, err := ecdh.X25519().NewPrivateKey(b)
	if err != nil {
		if key, err = ecdh.X25519().GenerateKey(rand.Reader); err != nil {
			return "", err
		}
	}
	var got struct {
		Bridges []LinkConf `json:"bridges"`
	}
	if err := json.Unmarshal([]byte(ask(askJoin+base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())+`"}`)), &got); err != nil {
		return "", err
	}
	if len(got.Bridges) == 0 {
		return "", errors.New("сервер не выдал ключи")
	}
	for i := range got.Bridges {
		if l := &got.Bridges[i]; l.Kind == "awg" && l.AWG != nil {
			l.AWG.PrivateKey = base64.StdEncoding.EncodeToString(key.Bytes())
		}
	}
	out, err := json.Marshal(got)
	return string(out), err
}

// Guests passes a request about guests on to a server.
func (e *Engine) Guests(server, request string) string {
	err := errNoRoute
	for _, g := range e.routes.Load().groups {
		out, e := g.admin(server, request)
		if e == nil {
			return out
		}
		if e != errNoRoute {
			err = e
		}
	}
	text := "сервер не ответил"
	if err == errNoRoute {
		text = "Включи VPN через этот сервер"
	}
	b, _ := json.Marshal(map[string]string{"error": text})
	return string(b)
}
