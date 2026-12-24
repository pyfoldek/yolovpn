package server

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"yolovpn/core"
)

func newKey(t *testing.T) string {
	k, err := keyPair()
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(k.PublicKey().Bytes())
}

// A phone at the door gets keys of its own, the same ones every time, and nobody else does.
func TestJoin(t *testing.T) {
	c, err := NewConfig("test", "127.0.0.1", freePort(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddClient("phone"); err != nil {
		t.Fatal(err)
	}
	if err := c.PutBridge("wg", "", freePort(t)); err != nil {
		t.Fatal(err)
	}
	if err := c.PutBridge("sni", "vk.com", 2083); err != nil {
		t.Fatal(err)
	}
	if _, err := c.OpenDoor(); err != nil {
		t.Fatal(err)
	}
	a, _ := cable()
	d, err := c.Device(awgWire{a})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	saved := 0
	h := NewHub(c, d, func() error { saved++; return nil })
	ask := func(who, key string) (kinds map[string]core.LinkConf, bad string) {
		var out struct {
			Bridges []core.LinkConf
			Error   string
		}
		if err := json.Unmarshal(h.request(who, false, must(map[string]string{"op": "join", "key": key})), &out); err != nil {
			t.Fatal(err)
		}
		kinds = map[string]core.LinkConf{}
		for _, l := range out.Bridges {
			kinds[l.Kind] = l
		}
		return kinds, out.Error
	}
	first, second := newKey(t), newKey(t)
	x, bad := ask(h.door, first)
	if bad != "" || x["awg"].AWG == nil || x["wg"].AWG == nil || x["bridge"].Xray == nil || x["awg"].AWG.PrivateKey != "" {
		t.Fatal(x, bad)
	}
	again, _ := ask(h.door, first)
	other, _ := ask(h.door, second)
	if again["awg"].AWG.Addresses[0] != "10.77.1.1/32" || again["awg"].AWG.Preshared != x["awg"].AWG.Preshared || saved != 2 {
		t.Error("not the same phone", again["awg"].AWG, saved)
	}
	if other["awg"].AWG.Addresses[0] != "10.77.1.2/32" || len(c.Clients) != 4 {
		t.Error("not another phone", other["awg"].AWG)
	}
	for who, key := range map[string]string{c.Clients[0].Address: newKey(t), "": newKey(t), h.door: c.Clients[0].PublicKey} {
		if l, bad := ask(who, key); bad == "" || len(l) != 0 {
			t.Error("let in", who)
		}
	}
	if _, bad := ask(h.door, "x\nprivate_key=1"); bad == "" {
		t.Error("a key that is none")
	}
	for range joinsMost {
		_, bad = ask(h.door, newKey(t))
	}
	if bad == "" {
		t.Error("no end to new phones")
	}
	c.CloseDoor()
	if len(c.Clients) != 1 {
		t.Error("they stay when the door is closed")
	}
}
