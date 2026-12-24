package core

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

var errNoRoute = errors.New("нет рабочего маршрута")

func (s *Server) kinds(kind string) bool {
	return slices.ContainsFunc(s.Links, func(l LinkConf) bool { return l.Kind == kind })
}

type candidate struct {
	server *Server
	link   int
}

func (c candidate) key() string  { return c.server.ID + "/" + c.way() }
func (c candidate) kind() string { return c.server.Links[c.link].Kind }

// active is a link that works, and what came through it.
type active struct {
	Link
	candidate
	ping time.Duration
	counters
	session atomic.Int32
	mask    int
}

// group finds the best way out among its candidates and changes it when it stops working.
type group struct {
	name       string
	dns        DNSConfig
	backup     *DNSConfig
	memory     *memory
	cdn        bool // the CDN first
	fast       bool // the best of the usual ways, and what has worked in this network goes first
	candidates []candidate
	open       func(candidate, int) (Link, error)
	changed    func()

	cur     atomic.Pointer[active]
	mu      sync.Mutex
	ready   chan struct{} // closed when cur is set
	pings   map[string]int
	failed  string
	racing  atomic.Bool
	suspect chan struct{}
	again   chan struct{} // look for a better way at once
	ctx     context.Context
	cancel  context.CancelFunc
	// followers are the chains that go through it: they move along with every new link
	followers []*group

	streams    map[*Stream]struct{}
	twin       atomic.Int32
	second     *active // the link in the second network
	secondOn   bool
	secondBad  time.Time
	noiseUntil atomic.Int64
	noising    atomic.Bool
	bridged    time.Time // when the bridge was last in use, only for run and race
	rechecks   int       // how often it was tried since then
	escaped    time.Time // when the others were last tried instead of it
	pinged     time.Time // when its streams were last kept awake
	looked     atomic.Int64
	listed     atomic.Bool   // the network lets only known sites through
	frozen     chan struct{} // the link in use lets only a little through
	silence    time.Duration // how long nothing may come before a connection counts as frozen
	tries      atomic.Int32  // every failure of Reality changes its mask
}

func newGroup(name string, c *Config, m *memory, cs []candidate, open func(candidate, int) (Link, error), changed func()) *group {
	g := &group{name: name, dns: c.DNS, backup: c.Backup, memory: m, streams: map[*Stream]struct{}{}, again: make(chan struct{}, 1), frozen: make(chan struct{}, 1), silence: 6 * time.Second, cdn: c.Prefer == "" || c.Prefer == WayCDN, fast: c.Prefer == WayFast, candidates: cs, open: open, changed: changed,
		ready: make(chan struct{}), pings: map[string]int{}, suspect: make(chan struct{}, 1)}
	g.ctx, g.cancel = context.WithCancel(context.Background())
	return g
}

func (g *group) start() { go g.run() }

func (g *group) run() {
	defer func() {
		if a := g.cur.Swap(nil); a != nil {
			a.Close()
		}
		g.setSecond(false)
		g.mu.Lock()
		left := g.streams
		g.streams = map[*Stream]struct{}{}
		g.mu.Unlock()
		for s := range left {
			s.kill(errNoRoute, false)
		}
	}()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	backoff := time.Second
	var lastUp, lastDown int64
	silent := 0
	var asked int64 // what the apps have sent since something last came back
	for g.ctx.Err() == nil {
		if g.cur.Load() == nil {
			if !g.race(g.usable(), false) {
				select {
				case <-time.After(backoff):
				case <-g.suspect:
				case <-g.again:
				case <-g.ctx.Done():
				}
				backoff = min(backoff*2, 30*time.Second)
				continue
			}
			backoff, lastUp, lastDown, silent = time.Second, 0, 0, 0
		}
		select {
		case <-g.ctx.Done():
			return
		case <-g.suspect:
			silent = 2
		case <-g.again:
			g.race(g.usable(), false)
			continue
		case <-g.frozen:
			// if nothing else works it is still better than nothing
			if g.race(g.usable(), true) {
				lastUp, lastDown, silent, asked = 0, 0, 0, 0
			}
			continue
		case <-tick.C:
			a := g.cur.Load()
			if a.kind() == "bridge" {
				g.bridged = time.Now()
				if time.Since(g.pinged) > bridgePing {
					g.pinged = time.Now()
					g.ping()
				}
			}
			if l := g.better(a.candidate); len(l) > 0 && time.Since(g.escaped) > g.pause() {
				g.rechecks++
				g.escaped = time.Now()
				if g.race(l, true) {
					lastUp, lastDown, silent = 0, 0, 0
					continue
				}
			}
			up, down := a.up.Load(), a.down.Load()
			if down != lastDown {
				asked = 0
			} else {
				asked += up - lastUp
			}
			if asked > stalledAt && a.session.Load() != 0 && len(g.usable()) > 1 {
				// the probe gets its answers and the apps do not. A session answers to everything that is sent, so it
				// is no upload.
				asked = 0
				g.leave(a)
				continue
			}
			if up > lastUp && down == lastDown {
				silent++
			} else {
				silent = 0
			}
			lastUp, lastDown = up, down
		}
		if silent >= 2 {
			silent = 0
			a := g.cur.Load()
			if _, err := g.probe(g.ctx, a, a.patience(3*time.Second)); err != nil && g.ctx.Err() == nil {
				g.race(g.usable(), false)
			}
		}
	}
}

// probe tries the link with the DNS, and with the spare one in case it is the DNS that is down.
func (g *group) probe(ctx context.Context, l Link, limit time.Duration) (time.Duration, error) {
	if g.backup == nil {
		return probe(ctx, l, g.dns, limit)
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	type result struct {
		ping time.Duration
		err  error
	}
	results := make(chan result, 2)
	go func() { p, err := probe(ctx, l, g.dns, limit); results <- result{p, err} }()
	go func() {
		select {
		case <-time.After(limit / 3):
		case <-ctx.Done():
		}
		p, err := probe(ctx, l, *g.backup, limit)
		results <- result{p, err}
	}()
	r := <-results
	if r.err != nil {
		r = <-results
	}
	return r.ping, r.err
}

// learned moves to the way that is known to work in the network of now.
func (g *group) learned() {
	a := g.cur.Load()
	if a == nil || !g.fast {
		return
	}
	if l, ok := g.memory.lesson(a.server.ID); ok && l.Kind != a.way() {
		select {
		case g.again <- struct{}{}:
		default:
		}
	}
}

// check asks for a look at the link in use.
func (g *group) check() {
	select {
	case g.suspect <- struct{}{}:
	default:
	}
}

// pause is how long another way is used before the better ones are tried again: at first soon, they may just have
// been late.
func (g *group) pause() time.Duration {
	if g.rechecks < 3 {
		return bridgeSoon
	}
	return bridgeAgain
}

// better are the ways to try again while this one is in use.
func (g *group) better(now candidate) (out []candidate) {
	if g.cdn && slices.ContainsFunc(g.usable(), func(c candidate) bool { return c.way() == WayCDN }) {
		if now.way() == WayCDN {
			return nil
		}
		for _, c := range g.usable() {
			if c.way() == WayCDN {
				out = append(out, c)
			}
		}
		return
	}
	if now.kind() != "bridge" {
		return nil
	}
	for _, c := range g.usable() {
		if c.kind() != "bridge" {
			out = append(out, c)
		}
	}
	return
}

// race tries the ways at once and takes the best of the first ones that answer.
// With keep the link in use stays if none does.
func (g *group) race(candidates []candidate, keep bool) bool {
	if len(candidates) == 0 {
		return false
	}
	if !keep {
		g.racing.Store(true)
		defer func() { g.racing.Store(false); g.changed() }()
		g.changed()
	}
	most := 12 * time.Second
	if slices.ContainsFunc(candidates, func(c candidate) bool { return c.kind() == "bridge" }) {
		most = 40 * time.Second
	}
	recent := time.Since(g.bridged) < 10*time.Minute
	type result struct {
		*active
		err error
	}
	ctx, cancel := context.WithTimeout(g.ctx, most)
	defer cancel()
	results := make(chan result, len(candidates))
	limit := make(chan struct{}, 8)
	preferred := func(c candidate) bool {
		if g.cdn {
			return c.way() == WayCDN
		}
		if l, ok := g.memory.lesson(c.server.ID); ok && g.fast {
			return c.way() == l.Kind
		}
		return c.kind() == "awg" || c.kind() == "hy2"
	}
	mixed := slices.ContainsFunc(candidates, preferred)
	for _, c := range candidates {
		go func() {
			// what is preferred gets a head start
			if !preferred(c) && (mixed || c.kind() == "bridge" && len(candidates) > 1) {
				start := 700 * time.Millisecond
				if g.cdn && mixed {
					// what was asked for gets its time
					if start = 7 * time.Second; c.kind() == "bridge" {
						start = 5 * time.Second
					}
				} else if c.kind() == "bridge" {
					if start = bridgeHead; recent {
						start = time.Second
					}
				} else if c.kind() == "call" || c.kind() == "wg" {
					// the last resort: plain WireGuard is what every filter knows
					start = 1800 * time.Millisecond
				}
				select {
				case <-time.After(start):
				case <-ctx.Done():
				}
			}
			select {
			case limit <- struct{}{}:
				defer func() { <-limit }()
			case <-ctx.Done():
				results <- result{err: ctx.Err()}
				return
			}
			mask := int(g.tries.Load())
			if l, ok := g.memory.lesson(c.server.ID); ok && l.Kind == c.way() {
				mask += l.Mask
			}
			l, err := g.open(c, mask)
			if err != nil {
				results <- result{err: err}
				return
			}
			a := &active{Link: l, candidate: c, mask: mask}
			if a.ping, err = g.probe(ctx, a, c.patience(8*time.Second)); err != nil {
				l.Close()
				results <- result{err: err}
				return
			}
			results <- result{active: a}
		}()
	}
	var best *active
	var grace <-chan time.Time
	left := len(candidates)
	var last error
loop:
	for left > 0 {
		select {
		case r := <-results:
			left--
			if r.err != nil {
				last = r.err
				g.tries.Add(1)
				continue
			}
			g.mu.Lock()
			g.pings[r.key()] = ms(r.ping)
			g.mu.Unlock()
			if best == nil {
				best, grace = r.active, time.After(200*time.Millisecond)
			} else if r.ping < best.ping*8/10 {
				best.Close()
				best = r.active
			} else {
				r.Close()
			}
		case <-grace:
			break loop
		}
	}
	if left > 0 {
		cancel()
		go func() {
			for range left {
				if r := <-results; r.active != nil {
					r.Close()
				}
			}
		}()
	}
	if best != nil && g.ctx.Err() != nil {
		best.Close()
		return false
	}
	if best == nil && keep {
		return false
	}
	if best == nil || best.kind() == "bridge" {
		g.look()
	} else {
		g.listed.Store(false)
		g.looked.Store(0)
	}
	g.mu.Lock()
	g.failed = ""
	if best == nil && last != nil {
		if g.failed = last.Error(); errors.Is(last, context.DeadlineExceeded) {
			g.failed = "Ни один путь до сервера не ответил"
		}
	}
	old := g.cur.Swap(best)
	select {
	case <-g.ready:
		if best == nil {
			g.ready = make(chan struct{})
		}
	default:
		if best != nil {
			close(g.ready)
		}
	}
	g.mu.Unlock()
	if old != nil {
		g.closeLink(old)
	}
	if best != nil {
		g.tries.Store(0)
		g.escaped = time.Now()
		if best.kind() == "bridge" {
			g.bridged = time.Now()
		}
		if g.fast {
			g.memory.learn(best.server.ID, best.way(), best.mask)
		}
		g.rechecks = 0
		go g.detect(best)
		go g.weigh(best)
		g.mu.Lock()
		followers := slices.Clone(g.followers)
		g.mu.Unlock()
		for _, f := range followers {
			if f.ctx.Err() == nil {
				go f.rebind()
			}
		}
	}
	return best != nil
}

// wait returns the link in use, or the next one if there is none now. It never falls back to the open network.
func (g *group) wait(ctx context.Context) (*active, error) {
	for {
		if a := g.cur.Load(); a != nil {
			return a, nil
		}
		g.mu.Lock()
		ready := g.ready
		g.mu.Unlock()
		select {
		case <-ready:
			if g.cur.Load() == nil {
				// replaced between the two looks
				time.Sleep(10 * time.Millisecond)
			}
		case <-ctx.Done():
			return nil, errNoRoute
		case <-g.ctx.Done():
			return nil, errNoRoute
		}
	}
}

func (g *group) dialTCP(ctx context.Context, to netip.AddrPort) (net.Conn, *active, error) {
	a, err := g.wait(ctx)
	if err != nil {
		return nil, nil, err
	}
	// a tunnel that has died says nothing, so a slow answer is a reason to look
	slow := time.AfterFunc(a.patience(3*time.Second), g.check)
	c, err := a.DialTCP(ctx, to)
	slow.Stop()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			g.check()
		}
		return nil, nil, err
	}
	return c, a, nil
}

func (g *group) rebind() {
	if a := g.cur.Load(); a != nil {
		a.Rebind()
		if a.kind() == "hy2" {
			// QUIC would go on with the socket of the old network
			select {
			case g.again <- struct{}{}:
			default:
			}
			return
		}
		if a.kind() == "xray" || a.kind() == "ss" || a.kind() == "bridge" {
			// its connections belong to the old network, a stream is faster in a new one
			g.cut(a)
		}
	}
	g.check()
}

type linkState struct {
	Server string         `json:"server"`
	Kind   string         `json:"kind"`
	Ping   int            `json:"ping"`
	State  string         `json:"state"` // on | search | fail
	Error  string         `json:"error,omitempty"`
	Pings  map[string]int `json:"pings,omitempty"`
	// Session is set if connections outlive the tunnel, Owner if the server takes requests about guests.
	Session bool `json:"session,omitempty"`
	Owner   bool `json:"owner,omitempty"`
	Second  bool `json:"second,omitempty"`
}

func (g *group) state() linkState {
	s := linkState{State: "search"}
	g.mu.Lock()
	defer g.mu.Unlock()
	if a := g.cur.Load(); a != nil {
		s = linkState{Server: a.server.ID, Kind: a.way(), Ping: ms(a.ping), State: "on"}
		v := a.session.Load()
		s.Session, s.Owner = v != 0, v&sessionOwner != 0
		s.Second = s.Session && g.secondOn && g.twin.Load() != twinOff && a.server.kinds("xray")
	} else if !g.racing.Load() && g.failed != "" {
		s.State, s.Error = "fail", g.failed
	}
	s.Pings = make(map[string]int, len(g.pings))
	for k, v := range g.pings {
		s.Pings[k] = v
	}
	return s
}

// candidatesOf lists the ways to reach the servers, all of them if none are named.
func candidatesOf(c *Config, ids []string, only string) []candidate {
	var cs []candidate
	for i := range c.Servers {
		s := &c.Servers[i]
		if len(ids) > 0 && !slices.Contains(ids, s.ID) {
			continue
		}
		for j, l := range s.Links {
			if only == "" || l.Kind == only {
				cs = append(cs, candidate{s, j})
			}
		}
	}
	return cs
}

func ms(d time.Duration) int { return max(1, int(d.Milliseconds())) }
