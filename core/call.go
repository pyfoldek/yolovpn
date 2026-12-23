package core

import (
	"crypto/rand"
	"encoding/binary"
	"net"
	"slices"
	"sync"
	"time"
)

// A "call" link is AmneziaWG whose packets begin like those of a call: a question to a STUN server, then RTP headers.
// What follows the header is encrypted by AmneziaWG and looks random, as the sound and picture of a call do.

// CallPort is where a server of one's own takes calls. It is the usual port of STUN.
const CallPort = 3478

const (
	rtpHeader  = 12
	stunCookie = 0x2112A442
)

// IsSTUN says whether a packet is of STUN and not of RTP.
func IsSTUN(b []byte) bool {
	return len(b) >= 20 && b[0] < 2 && binary.BigEndian.Uint32(b[4:]) == stunCookie
}

// RTP puts headers in front of packets and takes them off.
type RTP struct {
	mu    sync.Mutex
	seq   uint16
	ssrc  uint32
	start time.Time
}

func NewRTP() *RTP {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return &RTP{seq: binary.BigEndian.Uint16(b[:]), ssrc: binary.BigEndian.Uint32(b[2:]), start: time.Now()}
}

func (r *RTP) Wrap(p []byte) []byte {
	b := make([]byte, rtpHeader, rtpHeader+len(p))
	r.mu.Lock()
	r.seq++
	seq := r.seq
	r.mu.Unlock()
	b[0], b[1] = 0x80, 111
	binary.BigEndian.PutUint16(b[2:], seq)
	binary.BigEndian.PutUint32(b[4:], uint32(time.Since(r.start).Milliseconds()*48))
	binary.BigEndian.PutUint32(b[8:], r.ssrc)
	return append(b, p...)
}

// Unwrap returns what follows the header, false if there is no such header.
func Unwrap(b []byte) ([]byte, bool) {
	if len(b) <= rtpHeader || b[0] != 0x80 {
		return nil, false
	}
	return b[rtpHeader:], true
}

// StunRequest is what a call begins with.
func StunRequest() []byte {
	b := make([]byte, 20)
	b[1] = 1
	binary.BigEndian.PutUint32(b[4:], stunCookie)
	_, _ = rand.Read(b[8:])
	return b
}

type callConn struct {
	*net.UDPConn
	rtp  *RTP
	mu   sync.Mutex
	rang time.Time
}

func dialCall() (net.PacketConn, error) {
	c, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return nil, err
	}
	_ = c.SetReadBuffer(4 << 20)
	_ = c.SetWriteBuffer(4 << 20)
	return &callConn{UDPConn: c, rtp: NewRTP()}, nil
}

func (c *callConn) WriteTo(p []byte, to net.Addr) (int, error) {
	c.mu.Lock()
	ring := time.Since(c.rang) > 20*time.Second
	if ring {
		c.rang = time.Now()
	}
	c.mu.Unlock()
	if ring {
		_, _ = c.UDPConn.WriteTo(StunRequest(), to)
	}
	if _, err := c.UDPConn.WriteTo(c.rtp.Wrap(p), to); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *callConn) ReadFrom(p []byte) (int, net.Addr, error) {
	for {
		n, from, err := c.UDPConn.ReadFrom(p)
		if err != nil {
			return 0, from, err
		}
		if body, ok := Unwrap(p[:n]); ok {
			return copy(p, body), from, nil
		}
	}
}

// WithCall returns the server as the engine sees it.
func WithCall(s Server) Server {
	c := Config{Servers: []Server{s}}
	withCall(&c)
	return c.Servers[0]
}

// withCall gives every server of one's own the way that looks like a call. Nothing of it is kept in the settings.
func withCall(c *Config) {
	for i := range c.Servers {
		s := &c.Servers[i]
		if _, own := s.token(); !own || s.kinds("call") {
			continue
		}
		j := slices.IndexFunc(s.Links, func(l LinkConf) bool { return l.Kind == "awg" && l.AWG != nil })
		if j < 0 {
			continue
		}
		host, _, err := net.SplitHostPort(s.Links[j].AWG.Endpoint)
		if err != nil {
			continue
		}
		a := *s.Links[j].AWG
		a.Endpoint = net.JoinHostPort(host, "3478")
		s.Links = append(slices.Clone(s.Links), LinkConf{Kind: "call", Name: "Под звонок", AWG: &a})
	}
}
