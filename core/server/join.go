package server

import (
	"cmp"
	"encoding/base64"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"yolovpn/core"
)

// Whoever comes by the door may ask for keys of the AmneziaWG kind, which can't be shared. The phone makes them itself
// and tells only the public one. Everything else goes on with the keys of the door.
const (
	joinedMost = 4000
	joinsMost  = 60 // new ones in a minute, all phones together
)

var joinedFrom = netip.MustParseAddr("10.77.1.1")

func (c *Config) awgLink(k *Client) (core.LinkConf, error) {
	own, err := privateKey(c.AWGKey, base64.StdEncoding)
	if err != nil {
		return core.LinkConf{}, err
	}
	return core.LinkConf{Kind: "awg", Name: "AmneziaWG", AWG: &core.AWGConf{Addresses: []string{k.Address + "/32"},
		PublicKey: base64.StdEncoding.EncodeToString(own.PublicKey().Bytes()), Preshared: k.Preshared,
		Endpoint: net.JoinHostPort(c.Host, strconv.Itoa(c.AWGPort)), Params: c.Params}}, nil
}

// join lets a phone in, or finds the one that has this key already. It is called with the lock.
func (h *Hub) join(key string) ([]core.LinkConf, error) {
	c := h.conf
	if b, err := base64.StdEncoding.DecodeString(key); err != nil || len(b) != 32 || base64.StdEncoding.EncodeToString(b) != key {
		return nil, errors.New("неверный ключ")
	}
	today := time.Now().Unix() / 86400
	i := slices.IndexFunc(c.Clients, func(k Client) bool { return k.PublicKey == key })
	switch {
	case i >= 0 && !c.Clients[i].Joined:
		return nil, errors.New("неверный ключ")
	case i >= 0:
		if c.Clients[i].Seen != today {
			c.Clients[i].Seen = today
			if err := h.save(); err != nil {
				return nil, err
			}
		}
	default:
		now := time.Now()
		h.joins = slices.DeleteFunc(h.joins, func(t time.Time) bool { return now.Sub(t) > time.Minute })
		if len(h.joins) >= joinsMost {
			return nil, errors.New("слишком много новых телефонов, попробуй позже")
		}
		h.joins = append(h.joins, now)
		if err := h.makeRoom(); err != nil {
			return nil, err
		}
		prefix, err := netip.ParsePrefix(c.Subnet)
		if err != nil {
			return nil, err
		}
		used := map[string]bool{}
		for _, k := range c.Clients {
			used[k.Address] = true
		}
		ip := joinedFrom
		for used[ip.String()] {
			ip = ip.Next()
		}
		if !prefix.Contains(ip.Next()) {
			return nil, errors.New("адреса кончились")
		}
		k := Client{Name: "joined", PublicKey: key, Preshared: base64.StdEncoding.EncodeToString(random(32)), Address: ip.String(), Joined: true, Seen: today}
		c.Clients = append(c.Clients, k)
		i = len(c.Clients) - 1
		if err = h.save(); err == nil {
			err = h.admit(&k)
		}
		if err != nil {
			h.expel(&k)
			c.Clients = c.Clients[:i]
			_ = h.save()
			return nil, err
		}
	}
	k := &c.Clients[i]
	l, err := c.awgLink(k)
	if err != nil {
		return nil, err
	}
	return append([]core.LinkConf{l}, c.links(k)...), nil
}

// makeRoom shows out the phone that has not been seen for the longest. If it comes back it joins again.
func (h *Hub) makeRoom() error {
	var l []Client
	for _, k := range h.conf.Clients {
		if k.Joined {
			l = append(l, k)
		}
	}
	if len(l) < joinedMost {
		return nil
	}
	old := slices.MinFunc(l, func(a, b Client) int { return cmp.Compare(a.Seen, b.Seen) })
	h.expel(&old)
	h.conf.Clients = slices.DeleteFunc(h.conf.Clients, func(k Client) bool { return k.Address == old.Address })
	return nil
}
