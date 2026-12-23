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

type candidate struct {
	server *Server
	link   int
}

func (c candidate) key() string  { return c.server.ID + "/" + c.server.Links[c.link].Kind }
func (c candidate) kind() string { return c.server.Links[c.link].Kind }

// active is a link that works, and what came through it.
type active struct {
	Link
	candidate
	ping time.Duration
	counters
}

// group finds the best way out among its candidates and changes it when it stops working.
type group struct {
	name       string
	dns        DNSConfig
	stealth    bool
	candidates []candidate
	open       func(candidate) (Link, error)
	changed    func()

	cur     atomic.Pointer[active]
	mu      sync.Mutex
	ready   chan struct{} // closed when cur is set
	pings   map[string]int
	failed  string
	racing  atomic.Bool
	suspect chan struct{}
	ctx     context.Context
	cancel  context.CancelFunc
	// followers are the chains that go through it: they move along with every new link
	followers []*group
}

func newGroup(name string, dns DNSConfig, stealth bool, cs []candidate, open func(candidate) (Link, error), changed func()) *group {
	g := &group{name: name, dns: dns, stealth: stealth, candidates: cs, open: open, changed: changed,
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
	}()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	backoff := time.Second
	var lastUp, lastDown int64
	silent := 0
	for g.ctx.Err() == nil {
		if g.cur.Load() == nil {
			if !g.race() {
				select {
				case <-time.After(backoff):
				case <-g.suspect:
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
		case <-tick.C:
			a := g.cur.Load()
			up, down := a.up.Load(), a.down.Load()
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
			if _, err := probe(g.ctx, a, g.dns, 3*time.Second); err != nil && g.ctx.Err() == nil {
				g.race()
			}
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

// race tries all ways at once and takes the best of the first ones that answer.
func (g *group) race() bool {
	g.racing.Store(true)
	defer func() { g.racing.Store(false); g.changed() }()
	g.changed()
	type result struct {
		*active
		err error
	}
	ctx, cancel := context.WithTimeout(g.ctx, 12*time.Second)
	defer cancel()
	results := make(chan result, len(g.candidates))
	limit := make(chan struct{}, 8)
	preferred := func(c candidate) bool { return (c.kind() == "xray") == g.stealth }
	mixed := slices.ContainsFunc(g.candidates, preferred)
	for _, c := range g.candidates {
		go func() {
			// what is preferred gets a head start
			if mixed && !preferred(c) {
				select {
				case <-time.After(700 * time.Millisecond):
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
			l, err := g.open(c)
			if err != nil {
				results <- result{err: err}
				return
			}
			a := &active{Link: l, candidate: c}
			if a.ping, err = probe(ctx, a, g.dns, 8*time.Second); err != nil {
				l.Close()
				results <- result{err: err}
				return
			}
			results <- result{active: a}
		}()
	}
	var best *active
	var grace <-chan time.Time
	left := len(g.candidates)
	var last error
loop:
	for left > 0 {
		select {
		case r := <-results:
			left--
			if r.err != nil {
				last = r.err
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
	g.mu.Lock()
	g.failed = ""
	if best == nil && last != nil {
		g.failed = last.Error()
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
		old.Close()
	}
	if best != nil {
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
	slow := time.AfterFunc(3*time.Second, g.check)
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
}

func (g *group) state() linkState {
	s := linkState{State: "search"}
	g.mu.Lock()
	defer g.mu.Unlock()
	if a := g.cur.Load(); a != nil {
		s = linkState{Server: a.server.ID, Kind: a.kind(), Ping: ms(a.ping), State: "on"}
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
