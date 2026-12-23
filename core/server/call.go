package server

import (
	"encoding/binary"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"yolovpn/core"
)

const callsMost = 512

type call struct {
	out      *net.UDPConn // to AmneziaWG on this machine
	rtp      *core.RTP
	answered atomic.Bool
}

// ServeCall takes the headers of a call off and hands the packets to AmneziaWG, and the other way round.
func ServeCall(in *net.UDPConn, awgPort int) {
	_ = in.SetReadBuffer(4 << 20)
	_ = in.SetWriteBuffer(4 << 20)
	var mu sync.Mutex
	calls := map[netip.AddrPort]*call{}
	to := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: awgPort}
	b := make([]byte, 65535)
	for {
		n, from, err := in.ReadFromUDPAddrPort(b)
		if err != nil {
			return
		}
		if core.IsSTUN(b[:n]) {
			if binary.BigEndian.Uint16(b) == 1 {
				_, _ = in.WriteToUDPAddrPort(stunAnswer(b[:20], from), from)
			}
			continue
		}
		body, ok := core.Unwrap(b[:n])
		if !ok {
			continue
		}
		mu.Lock()
		c := calls[from]
		if c == nil && len(calls) < callsMost {
			if out, err := net.DialUDP("udp4", nil, to); err == nil {
				_ = out.SetReadBuffer(2 << 20)
				c = &call{out: out, rtp: core.NewRTP()}
				calls[from] = c
				go func() {
					defer func() {
						_ = out.Close()
						mu.Lock()
						delete(calls, from)
						mu.Unlock()
					}()
					p := make([]byte, 65535)
					for {
						// who AmneziaWG does not answer is not kept for long
						wait := 15 * time.Second
						if c.answered.Load() {
							wait = 3 * time.Minute
						}
						_ = out.SetReadDeadline(time.Now().Add(wait))
						n, err := out.Read(p)
						if err != nil {
							return
						}
						c.answered.Store(true)
						_, _ = in.WriteToUDPAddrPort(c.rtp.Wrap(p[:n]), from)
					}
				}()
			}
		}
		mu.Unlock()
		if c != nil {
			_, _ = c.out.Write(body)
		}
	}
}

// stunAnswer tells the asker its address, as any STUN server does.
func stunAnswer(q []byte, from netip.AddrPort) []byte {
	b := make([]byte, 32)
	b[0], b[1], b[3] = 1, 1, 12
	copy(b[4:20], q[4:20])
	b[21], b[23], b[25] = 0x20, 8, 1
	binary.BigEndian.PutUint16(b[26:], from.Port()^0x2112)
	ip := from.Addr().Unmap().As4()
	binary.BigEndian.PutUint32(b[28:], binary.BigEndian.Uint32(ip[:])^0x2112A442)
	return b
}
