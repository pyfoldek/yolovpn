package core

import (
	"encoding/json"
	"testing"
)

func TestRussian(t *testing.T) {
	for h, want := range map[string]bool{"www.gosuslugi.ru": true, "xn--80ak6aa92e.xn--p1ai": true, "sun9-1.userapi.com": true, "YA.RU.": true,
		"example.com": false, "ru": false, "notvk.com": false, "ru.wikipedia.org": false, "": false, "10.0.0.1": false} {
		if isRussian(h) != want {
			t.Error(h, !want)
		}
	}
}

func TestBridgeOrder(t *testing.T) {
	s := &Server{ID: "a", Links: []LinkConf{{Kind: "awg"}, {Kind: "bridge", Xray: json.RawMessage(`{"streamSettings":{"xhttpSettings":{}}}`)},
		{Kind: "bridge", Xray: json.RawMessage(`{"streamSettings":{"realitySettings":{}}}`)}}}
	cs := []candidate{{s, 0}, {s, 1}, {s, 2}}
	for bypass, want := range map[string]int{"": 1, "cdn": 1, "sni": 2} {
		g := newGroup("x", &Config{Prefer: "bridge", Bypass: bypass}, &memory{}, false, cs, nil, func() {})
		l := g.better(cs[0])
		if len(l) != 1 || l[0].link != want {
			t.Error(bypass, l)
		}
		if len(g.better(cs[want])) != 0 {
			t.Error("nothing is better than what was asked for")
		}
	}
	g := newGroup("x", &Config{Prefer: "auto"}, &memory{}, false, cs, nil, func() {})
	if l := g.better(cs[1]); len(l) != 1 || l[0].link != 0 {
		t.Error("the usual ways are better than a bridge", l)
	}
	if len(g.better(cs[0])) != 0 {
		t.Error("a bridge is not better")
	}
}
