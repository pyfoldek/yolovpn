package server

import (
	"testing"

	"yolovpn/core"
)

// A guest may be in a network where nothing but the bridges works, so they come with the invitation.
func TestInviteHasBridges(t *testing.T) {
	c, err := NewConfig("test", "127.0.0.1", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.PutBridge("cdn", "cdn.example.com", 20945); err != nil {
		t.Fatal(err)
	}
	if err := c.PutBridge("sni", "vk.com", 2083); err != nil {
		t.Fatal(err)
	}
	s, err := c.AddClient("guest")
	if err != nil {
		t.Fatal(err)
	}
	k := &c.Clients[len(c.Clients)-1]
	k.Guest = true
	s.Links = append(s.Links, c.links(k)...)
	text, err := core.Bundle([]core.Server{*s})
	if err != nil {
		t.Fatal(err)
	}
	got, err := core.Import(text)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, l := range got[0].Links {
		if l.Kind == "bridge" {
			n++
		}
	}
	t.Log(len(s.Links), "links before,", len(got[0].Links), "after")
	if n != 2 {
		t.Fatal("bridges in the invitation:", n)
	}
}
