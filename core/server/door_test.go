package server

import (
	"testing"

	"yolovpn/core"
)

// The link of the door is in the app, so it has to stay the same, and it can't have what is for one phone only.
func TestDoor(t *testing.T) {
	c, err := NewConfig("test", "127.0.0.1", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.AddReality("127.0.0.1", 2, "example.com:443", "example.com"); err != nil {
		t.Fatal(err)
	}
	if err := c.PutBridge("cdn", "cdn.example.com", 20945); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddClient("phone"); err != nil {
		t.Fatal(err)
	}
	link := func() string {
		s, err := c.OpenDoor()
		if err != nil {
			t.Fatal(err)
		}
		text, err := core.Bundle([]core.Server{*s})
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	first := link()
	if first != link() || len(c.Clients) != 2 {
		t.Fatal("another door")
	}
	got, err := core.Import(first)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Token == "" || len(got[0].Links) != 2 {
		t.Fatal(len(got[0].Links), "links")
	}
	for _, l := range got[0].Links {
		if l.AWG != nil {
			t.Fatal("AmneziaWG is for one phone")
		}
	}
	if k := c.Clients[1]; k.Owner || k.Guest || !k.Open() {
		t.Fatal("the door is not a guest and not the owner")
	}
	c.CloseDoor()
	if len(c.Clients) != 1 || c.Clients[0].Name != "phone" {
		t.Fatal("not closed")
	}
}
