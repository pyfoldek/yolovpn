package core

import (
	"bytes"
	"io"
	"net"
	"net/netip"
	"time"
)

// A trap takes what a tracker would have been sent. Apps that get "no such name" often ask again and again; one that
// gets an address and a silent or an empty answer has less reason to. HTTPS can't be answered without a certificate
// that the phone trusts, and there is none, so such a connection is only held.

var trapAddr = netip.MustParseAddr("198.18.0.1")

const (
	trapsMost = 192
	trapHold  = 20 * time.Second
)

var methods = [][]byte{[]byte("GET "), []byte("POST "), []byte("PUT "), []byte("HEAD "), []byte("OPTIONS ")}

func (e *Engine) trap(conn net.Conn, udp bool) {
	if e.traps.Add(1) > trapsMost {
		e.traps.Add(-1)
		return
	}
	defer e.traps.Add(-1)
	t := time.AfterFunc(trapHold, func() { conn.Close() })
	defer t.Stop()
	p := make([]byte, 2048)
	n, err := conn.Read(p)
	if err != nil {
		return
	}
	for _, m := range methods {
		if !udp && bytes.HasPrefix(p[:n], m) {
			_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}")
			return
		}
	}
	_, _ = io.Copy(io.Discard, conn)
}
