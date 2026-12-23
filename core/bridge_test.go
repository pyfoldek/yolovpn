package core

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

// strict closes a connection that has brought nothing to the phone for a while, as a CDN does.
func strict(from, to net.Conn, limit time.Duration) {
	defer from.Close()
	defer to.Close()
	b := make([]byte, 32<<10)
	for {
		_ = from.SetReadDeadline(time.Now().Add(limit))
		n, err := from.Read(b)
		if err != nil {
			return
		}
		if _, err = to.Write(b[:n]); err != nil {
			return
		}
	}
}

func TestPing(t *testing.T) {
	for _, on := range []bool{true, false} {
		lost := make(chan struct{}, 1)
		gone := func() {
			select {
			case lost <- struct{}{}:
			default:
			}
		}
		client, server := NewStream(false, gone, nil), NewStream(false, nil, nil)
		c1, c2 := net.Pipe()
		s1, s2 := net.Pipe()
		go strict(s1, c2, 600*time.Millisecond)
		go func() { _, _ = io.Copy(s1, c2) }()
		server.Attach(s2, nil, 0, 0)
		client.Attach(c1, nil, 0, 0)
		stop := time.After(2 * time.Second)
		tick := time.NewTicker(200 * time.Millisecond)
		over := false
		for !over {
			select {
			case <-tick.C:
				if on {
					client.Ping()
				}
			case <-lost:
				if on {
					t.Error("closed in spite of the signs of life")
				}
				over, on = true, true
			case <-stop:
				if !on {
					t.Error("the silent one should have been closed")
				}
				over = true
			}
		}
		tick.Stop()
		client.Kill()
		server.Kill()
	}
	// the other side is there and says nothing
	lost := make(chan struct{})
	s := NewStream(false, func() { close(lost) }, nil)
	c1, c2 := net.Pipe()
	go func() { _, _ = io.Copy(io.Discard, c2) }()
	s.Attach(c1, nil, 0, 0)
	s.Ping()
	time.Sleep(50 * time.Millisecond)
	s.Ping()
	select {
	case <-lost:
	case <-time.After(time.Second):
		t.Error("a dead carrier was kept")
	}
	s.Kill()
}

// TestLive goes to a real server over its bridges only. YOLO_LIVE is a file with the link of a client.
func TestLive(t *testing.T) {
	path := os.Getenv("YOLO_LIVE")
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
	conf := &Config{DNS: DNSConfig{Address: "9.9.9.9", Name: "dns.quad9.net"}}
	open := func(c candidate, _ int) (Link, error) { return newXray(c.server.Links[c.link].Xray) }
	start := func(cs []candidate) (*group, *active) {
		g := newGroup("live", conf, &memory{lessons: map[string]map[string]Lesson{}}, false, cs, open, func() {})
		g.start()
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		a, err := g.wait(ctx)
		if err != nil {
			t.Fatal(cs, err)
		}
		for i := 0; a.session.Load() == 0 && i < 100; i++ {
			time.Sleep(100 * time.Millisecond)
		}
		if a.session.Load() == 0 {
			t.Fatal("no session")
		}
		return g, a
	}
	i := 0
	for s.Links[i].Kind != "xray" {
		i++
	}
	g, _ := start([]candidate{{s, i}})
	out, err := g.admin(s.ID, askBridges)
	if err != nil {
		t.Fatal(err)
	}
	g.cancel()
	var got struct{ Bridges []LinkConf }
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Bridges) == 0 {
		t.Fatal("no bridges", err)
	}
	for _, b := range got.Bridges {
		t.Run(b.Name, func(t *testing.T) {
			t.Parallel()
			s := &Server{ID: s.ID + b.Name, Links: append([]LinkConf{s.Links[0]}, b)}
			g, a := start([]candidate{{s, 1}})
			defer g.cancel()
			t.Log("ping", a.ping)
			c, _, err := g.openTCP(context.Background(), netip.MustParseAddrPort(os.Getenv("YOLO_SSH")), false)
			if err != nil {
				t.Fatal(err)
			}
			st, ok := c.(*Stream)
			if !ok {
				t.Fatal("not a session")
			}
			old := st.onEmpty
			lost := 0
			opened := time.Now()
			st.onEmpty = func() { lost++; t.Log("closed after", time.Since(opened)); old() }
			p := make([]byte, 256)
			if n, err := c.Read(p); err != nil || !strings.HasPrefix(string(p[:n]), "SSH-") {
				t.Fatal("no greeting", err)
			}
			time.Sleep(85 * time.Second)
			begin := time.Now()
			_, _ = io.WriteString(c, "SSH-2.0-check\r\n")
			stop := time.AfterFunc(10*time.Second, st.Kill)
			defer stop.Stop()
			if _, err := c.Read(p); err != nil {
				t.Fatal("dead after the silence:", err)
			}
			t.Log("answered after the silence in", time.Since(begin), "carriers lost", lost)
			if lost > 0 {
				t.Error("the way was closed", lost, "times")
			}
			_ = c.Close()
		})
	}
}
