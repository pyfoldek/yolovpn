package core

import (
	"context"
	"encoding/json"
	"io"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestLiveGuest invites a guest on a real server, tries every way of the link and shows the guest out.
// YOLO_OWNER is a file with the link of the owner.
func TestLiveGuest(t *testing.T) {
	path := os.Getenv("YOLO_OWNER")
	if path == "" {
		t.Skip()
	}
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	servers, err := Import(strings.TrimSpace(string(text)))
	if err != nil {
		t.Fatal(err)
	}
	conf := &Config{DNS: DNSConfig{Address: "193.33.167.81", Name: "dns.pyfold.org"}}
	start := func(s *Server, i int, within time.Duration) (*group, *active, error) {
		open := func(c candidate, _ int) (Link, error) {
			if l := c.server.Links[c.link]; l.Kind != "awg" && l.Kind != "call" {
				return newXray(l.Xray)
			}
			return newAWG(c.server.Links[c.link].AWG, nil)
		}
		g := newGroup("live", conf, &memory{lessons: map[string]map[string]Lesson{}}, []candidate{{s, i}}, open, func() {})
		g.start()
		ctx, cancel := context.WithTimeout(context.Background(), within)
		defer cancel()
		a, err := g.wait(ctx)
		return g, a, err
	}
	s := &servers[0]
	i := 0
	for s.Links[i].Kind != "xray" {
		i++
	}
	owner, a, err := start(s, i, 20*time.Second)
	defer owner.cancel()
	if err != nil {
		t.Fatal(err)
	}
	for n := 0; a.session.Load() == 0 && n < 100; n++ {
		time.Sleep(100 * time.Millisecond)
	}
	var got struct {
		Link, Error string
		Guests      []struct{ ID, Name string }
	}
	out, err := owner.admin(s.ID, `{"op":"add","name":"проверка","days":1,"gb":1}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Error != "" {
		t.Fatal(got.Error, err)
	}
	defer func() {
		for _, g := range got.Guests {
			if g.Name == "проверка" {
				q, _ := json.Marshal(map[string]string{"op": "remove", "id": g.ID})
				if _, err := owner.admin(s.ID, string(q)); err != nil {
					t.Error("the guest is still there", err)
				}
			}
		}
	}()
	guest, err := Import(got.Link)
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range guest[0].Links {
		begin := time.Now()
		g, a, err := start(&guest[0], i, 20*time.Second)
		if err != nil {
			t.Error(l.Kind, l.Name, "does not work:", g.state().Error)
		} else {
			t.Log(l.Kind, l.Name, "connected in", time.Since(begin).Round(time.Millisecond), "ping", a.ping.Round(time.Millisecond))
		}
		g.cancel()
	}
}

// TestLiveLink tries every way of a link on its own and wants a session on each. YOLO_LINK is a file with the link.
func TestLiveLink(t *testing.T) {
	path := os.Getenv("YOLO_LINK")
	if path == "" {
		t.Skip()
	}
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	servers, err := Import(strings.TrimSpace(string(text)))
	if err != nil {
		t.Fatal(err)
	}
	s := &servers[0]
	for i, l := range s.Links {
		t.Run(l.Name, func(t *testing.T) {
			t.Parallel()
			open := func(c candidate, _ int) (Link, error) { return newXray(c.server.Links[c.link].Xray) }
			g := newGroup("live", &Config{DNS: DNSConfig{Address: "193.33.167.81", Name: "dns.pyfold.org"}}, &memory{lessons: map[string]map[string]Lesson{}}, []candidate{{s, i}}, open, func() {})
			g.start()
			defer g.cancel()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			a, err := g.wait(ctx)
			if err != nil {
				t.Fatal(g.state().Error)
			}
			for n := 0; a.session.Load() == 0 && n < 100; n++ {
				time.Sleep(100 * time.Millisecond)
			}
			if a.session.Load() != sessionYes {
				t.Fatal("session", a.session.Load())
			}
			c, _, err := g.openTCP(ctx, netip.MustParseAddrPort("1.1.1.1:80"), false)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			_, _ = io.WriteString(c, "GET / HTTP/1.1\r\nHost: 1.1.1.1\r\nConnection: close\r\n\r\n")
			b := make([]byte, 12)
			if _, err := io.ReadFull(c, b); err != nil || !strings.HasPrefix(string(b), "HTTP/1.1") {
				t.Fatal("no answer from a site", err)
			}
			t.Log("ping", a.ping.Round(time.Millisecond), "site answered")
		})
	}
}

// TestLiveWays asks a real server for its ways and tries each of them. YOLO_OWNER is a file with the link of a client.
func TestLiveWays(t *testing.T) {
	path := os.Getenv("YOLO_OWNER")
	if path == "" {
		t.Skip()
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	l, err := Import(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	s := &l[0]
	i := slices.IndexFunc(s.Links, func(l LinkConf) bool { return l.Kind == "xray" })
	open := func(c candidate, _ int) (Link, error) { return openLink(c.server.Links[c.link]) }
	start := func(s *Server, i int) *group {
		g := newGroup("live", &Config{DNS: DNSConfig{Address: "193.33.167.81", Name: "dns.pyfold.org"}}, &memory{lessons: map[string]map[string]Lesson{}}, []candidate{{s, i}}, open, func() {})
		g.start()
		return g
	}
	wait := func(t *testing.T, g *group) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		a, err := g.wait(ctx)
		if err != nil {
			t.Fatal(err, g.state().Error)
		}
		for range 100 {
			if a.session.Load() != 0 {
				t.Log("ping", a.ping)
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("no session")
	}
	g := start(s, i)
	defer g.cancel()
	wait(t, g)
	out, err := g.admin(s.ID, askBridges)
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Bridges []LinkConf }
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	all := &Server{ID: s.ID, Links: slices.Concat(s.Links, got.Bridges)}
	fillKeys(all)
	for i := len(s.Links); i < len(all.Links); i++ {
		if all.Links[i].Kind == "bridge" && s.kinds("bridge") {
			continue
		}
		t.Run(all.Links[i].way(), func(t *testing.T) {
			t.Parallel()
			own := *all
			own.ID += own.Links[i].way()
			g := start(&own, i)
			t.Cleanup(g.cancel)
			wait(t, g)
		})
	}
}

// TestLiveDoor gets keys from a real server by the link that goes with the app and tries what they are for.
// YOLO_DOOR is a file with that link. One more phone stays on the server.
func TestLiveDoor(t *testing.T) {
	path := os.Getenv("YOLO_DOOR")
	if path == "" {
		t.Skip()
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	l, err := Import(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	s := &l[0]
	up := func(t *testing.T, s *Server, i int) *group {
		open := func(c candidate, _ int) (Link, error) { return openLink(c.server.Links[c.link]) }
		g := newGroup("live", &Config{DNS: DNSConfig{Address: "193.33.167.81", Name: "dns.pyfold.org"}}, &memory{lessons: map[string]map[string]Lesson{}}, []candidate{{s, i}}, open, func() {})
		g.start()
		t.Cleanup(g.cancel)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		a, err := g.wait(ctx)
		if err != nil {
			t.Fatal(err, g.state().Error)
		}
		for i := 0; a.session.Load() == 0; i++ {
			if i > 100 {
				t.Fatal("no session")
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Log(s.Links[i].way(), "ping", a.ping)
		return g
	}
	g := up(t, s, slices.IndexFunc(s.Links, func(l LinkConf) bool { return l.Kind == "xray" }))
	ask := func(q string) string {
		out, err := g.admin(s.ID, q)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	out, err := joined(s, ask)
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Bridges []LinkConf }
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	s.Links = append(s.Links[:1:1], got.Bridges...)
	if again, err := joined(s, ask); err != nil || again != out {
		t.Fatal("another phone the second time", err)
	}
	c := Config{Servers: []Server{*s}}
	fillKeys(&c.Servers[0])
	withCall(&c)
	seen := map[string]bool{}
	for i, l := range c.Servers[0].Links {
		seen[l.way()] = true
		if l.way() == "awg" || l.way() == "wg" || l.way() == "call" {
			// one after another: AmneziaWG and the call have the same keys
			t.Run(l.way(), func(t *testing.T) {
				one := c.Servers[0]
				one.ID += l.way()
				up(t, &one, i)
			})
		}
	}
	for _, w := range []string{"awg", "wg", "hy2", "xray", "ss", "call", "cdn", "sni"} {
		if !seen[w] {
			t.Error("the server has no", w)
		}
	}
}
