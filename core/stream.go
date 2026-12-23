package core

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// A Stream is one connection of an app that does not depend on the way it goes. Its bytes are numbered, they are kept
// until the other side has them, and any number of carriers may bring them: when one is lost the others go on, and a new
// one goes on from the same byte.

const (
	frameData  byte = iota + 1 // offset 8, length 2, bytes
	frameFin                   // offset 8
	frameAck                   // got 8, used 8
	frameReset                 //
	framePad                   // length 2, wanted 2, junk
)

const (
	chunkSize   = 16 << 10
	headerSize  = 11
	windowFirst = 512 << 10
	windowMost  = 4 << 20
	windowTight = 256 << 10
	cellSize    = 1100
)

var (
	errReset = errors.New("соединение сброшено")
	errGone  = errors.New("сервер забыл соединение")
	errFrame = errors.New("непонятный ответ сервера")

	held atomic.Int64
	// HeldMost is how much all streams together may keep before their windows get small.
	HeldMost int64 = 48 << 20
)

type chunk struct {
	off   uint64
	buf   []byte // the header and the bytes
	fin   bool
	on    []*carrier
	at    time.Time // sent last
	first time.Time
}

func (k *chunk) end() uint64 {
	if k.fin {
		return k.off + 1
	}
	return k.off + uint64(len(k.buf)-headerSize)
}

type carrier struct {
	conn       net.Conn
	r          *bufio.Reader
	greet      func(io.Reader) (got, used uint64, err error)
	link       *active
	ackR, ackC uint64
	due, again bool
	gone       bool
	ping       bool // ask for a sign of life
	asked      bool // and none has come yet
	pong       int  // give one of this size
}

type Stream struct {
	mu       sync.Mutex
	cond     *sync.Cond
	carriers []*carrier

	// what goes out
	queue             []*chunk
	from              int // nothing before this one waits to be sent for the first time
	next              uint64
	peerGot, peerUsed uint64
	window            uint64
	mark              uint64
	markAt            time.Time
	finished          bool
	rtt               time.Duration

	// what comes in
	got, used uint64
	ready     [][]byte
	early     map[uint64][]byte
	finAt     uint64
	finSeen   bool
	eof       bool

	noise    bool
	closing  bool
	reset    bool
	greeted  bool
	busy     bool
	err      error
	ackSoon  bool
	watching bool

	onEmpty func()              // the last carrier is lost
	onDead  func()              // it is over
	onStall func(time.Duration) // the other side has been silent for so long
	onBusy  func()              // a lot goes through it
}

// NewStream has no carriers yet. onEmpty is called when the last one is lost, onDead once at the end.
func NewStream(noise bool, onEmpty, onDead func()) *Stream {
	s := &Stream{noise: noise, onEmpty: onEmpty, onDead: onDead, window: windowFirst, markAt: time.Now(), early: map[uint64][]byte{}}
	s.cond = sync.NewCond(&s.mu)
	return s
}

// Position is what this side has got and what was taken out of it.
func (s *Stream) Position() (got, used uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.got, s.used
}

// Attach adds a carrier on the side of the server. got and used are the position of the other side.
func (s *Stream) Attach(conn net.Conn, r *bufio.Reader, got, used uint64) bool {
	s.mu.Lock()
	s.acked(got, used)
	s.mu.Unlock()
	return s.attach(&carrier{conn: conn, r: r}) != nil
}

func (s *Stream) attach(c *carrier) *carrier {
	if c.r == nil {
		c.r = bufio.NewReaderSize(c.conn, chunkSize)
	}
	s.mu.Lock()
	if s.err != nil {
		s.mu.Unlock()
		_ = c.conn.Close()
		return nil
	}
	c.due, c.again = true, s.got > 0
	s.carriers = append(s.carriers, c)
	s.from = 0
	s.cond.Broadcast()
	s.mu.Unlock()
	go s.receive(c)
	go s.send(c)
	return c
}

func (s *Stream) drop(c *carrier) {
	s.mu.Lock()
	if c.gone {
		s.mu.Unlock()
		return
	}
	c.gone = true
	s.carriers = slices.DeleteFunc(s.carriers, func(o *carrier) bool { return o == c })
	for _, k := range s.queue {
		k.on = slices.DeleteFunc(k.on, func(o *carrier) bool { return o == c })
	}
	s.from = 0
	empty := len(s.carriers) == 0 && s.err == nil
	settled := s.settled()
	s.cond.Broadcast()
	s.mu.Unlock()
	_ = c.conn.Close()
	if empty && settled {
		s.kill(nil, false)
	} else if empty && s.onEmpty != nil {
		s.onEmpty()
	}
}

// cut closes the carriers that go through a link.
func (s *Stream) cut(l *active) {
	s.mu.Lock()
	var out []*carrier
	for _, c := range s.carriers {
		if c.link == l {
			out = append(out, c)
		}
	}
	s.mu.Unlock()
	for _, c := range out {
		s.drop(c)
	}
}

func (s *Stream) settled() bool { return s.finished && len(s.queue) == 0 && s.eof }

func (s *Stream) kill(err error, reset bool) {
	s.mu.Lock()
	if s.err != nil {
		s.mu.Unlock()
		return
	}
	if err == nil {
		err = net.ErrClosed
	}
	s.err, s.reset = err, reset
	for _, k := range s.queue {
		held.Add(-int64(len(k.buf)))
	}
	s.queue = nil
	left := slices.Clone(s.carriers)
	s.cond.Broadcast()
	s.mu.Unlock()
	// the writers close them; one that hangs in a dead network does not get to it
	time.AfterFunc(2*time.Second, func() {
		for _, c := range left {
			_ = c.conn.Close()
		}
	})
	if s.onDead != nil {
		s.onDead()
	}
}

// Kill ends the stream at once and tells the other side.
func (s *Stream) Kill() { s.kill(errReset, true) }

// --- out

func (s *Stream) room() uint64 {
	w := s.window
	if held.Load() > HeldMost {
		w = min(w, windowTight)
	}
	if used := s.next - s.peerUsed; used < w {
		return w - used
	}
	return 0
}

func (s *Stream) Write(p []byte) (int, error) {
	n := 0
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(p) > 0 {
		for s.err == nil && !s.closing && !s.finished && s.room() == 0 {
			s.cond.Wait()
		}
		if s.err != nil {
			return n, s.err
		}
		if s.closing || s.finished {
			return n, io.ErrClosedPipe
		}
		most := chunkSize
		if s.noise {
			most = 200 + rand.IntN(chunkSize-200)
		}
		k := min(len(p), most, int(s.room()))
		var last *chunk
		if len(s.queue) > 0 {
			last = s.queue[len(s.queue)-1]
		}
		if last != nil && len(last.on) == 0 && last.first.IsZero() && !last.fin && len(last.buf)-headerSize+k <= chunkSize {
			last.buf = append(last.buf, p[:k]...)
			held.Add(int64(k))
		} else {
			b := make([]byte, headerSize, headerSize+k)
			s.push(&chunk{off: s.next, buf: append(b, p[:k]...)})
		}
		s.next += uint64(k)
		n += k
		p = p[k:]
		s.cond.Broadcast()
	}
	s.look()
	return n, nil
}

func (s *Stream) push(k *chunk) {
	s.queue = append(s.queue, k)
	held.Add(int64(len(k.buf)))
}

func (s *Stream) finish() {
	if !s.finished {
		s.finished = true
		s.push(&chunk{off: s.next, buf: make([]byte, headerSize), fin: true})
		s.next++
		s.cond.Broadcast()
	}
}

// CloseWrite says that nothing more will come from this side.
func (s *Stream) CloseWrite() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.finish()
	return nil
}

// Close lets what was written arrive, then ends the stream.
func (s *Stream) Close() error {
	s.mu.Lock()
	if s.closing || s.err != nil {
		s.mu.Unlock()
		return nil
	}
	s.closing = true
	s.finish()
	for _, c := range s.carriers {
		c.due = true
	}
	s.ready = nil
	s.cond.Broadcast()
	s.mu.Unlock()
	start := time.Now()
	var look func()
	look = func() {
		s.mu.Lock()
		empty, eof, over := len(s.queue) == 0, s.eof, s.err != nil
		s.mu.Unlock()
		switch {
		case over:
		case empty || time.Since(start) > 15*time.Second:
			s.kill(nil, !eof || !empty)
		default:
			time.AfterFunc(150*time.Millisecond, look)
		}
	}
	time.AfterFunc(120*time.Millisecond, look)
	return nil
}

// acked takes the position of the other side.
func (s *Stream) acked(got, used uint64) {
	if got > s.next || used > got {
		return
	}
	now := time.Now()
	if got > s.peerGot {
		s.peerGot = got
		n := 0
		for _, k := range s.queue {
			if k.end() > got {
				break
			}
			if len(k.on) == 1 && k.at == k.first {
				if d := now.Sub(k.at); s.rtt == 0 {
					s.rtt = d
				} else {
					s.rtt += (d - s.rtt) / 8
				}
			}
			held.Add(-int64(len(k.buf)))
			n++
		}
		s.queue = slices.Delete(s.queue, 0, n)
		s.from = max(0, s.from-n)
	}
	if used > s.peerUsed {
		s.peerUsed = used
		// who takes a whole window in a short time may have a larger one
		if used-s.mark >= s.window {
			if now.Sub(s.markAt) < 4*max(s.rtt, 50*time.Millisecond) {
				s.window = min(s.window*2, windowMost)
			}
			s.mark, s.markAt = used, now
		}
	}
	s.cond.Broadcast()
}

func (s *Stream) patience() time.Duration { return max(400*time.Millisecond, 3*s.rtt) }

// pull gives a carrier the next piece: one that got stuck on another carrier, or one that nobody has taken.
func (s *Stream) pull(c *carrier) *chunk {
	now := time.Now()
	if len(s.carriers) > 1 {
		for _, k := range s.queue[:min(len(s.queue), 64)] {
			if len(k.on) > 0 && !slices.Contains(k.on, c) && now.Sub(k.at) > s.patience() {
				return s.hand(k, c, now)
			}
		}
	}
	for ; s.from < len(s.queue); s.from++ {
		if k := s.queue[s.from]; len(k.on) == 0 {
			return s.hand(k, c, now)
		}
	}
	return nil
}

func (s *Stream) hand(k *chunk, c *carrier, now time.Time) *chunk {
	if k.first.IsZero() {
		k.first = now
		k.buf[0] = frameData
		if k.fin {
			k.buf[0] = frameFin
		}
		binary.BigEndian.PutUint64(k.buf[1:], k.off)
		binary.BigEndian.PutUint16(k.buf[9:], uint16(len(k.buf)-headerSize))
	}
	k.at = now
	k.on = append(k.on, c)
	return k
}

func (s *Stream) send(c *carrier) {
	w := bufio.NewWriterSize(c.conn, 4<<10)
	burst := 0
	var ack [17]byte
	for {
		s.mu.Lock()
		var k *chunk
		var tell bool
		for {
			if c.gone {
				s.mu.Unlock()
				return
			}
			if s.err != nil {
				reset := s.reset
				s.mu.Unlock()
				if reset {
					_ = w.WriteByte(frameReset)
				}
				_ = w.Flush()
				_ = c.conn.Close()
				return
			}
			moved := s.got != c.ackR || s.used != c.ackC
			tell = c.again || c.due && moved || s.got-c.ackR >= 64<<10 || s.used-c.ackC >= 128<<10
			if k = s.pull(c); k != nil {
				tell = tell || moved
				break
			}
			if tell || c.ping || c.pong > 0 {
				break
			}
			if w.Buffered() > 0 || burst > 0 {
				s.mu.Unlock()
				var err error
				if s.noise && burst > 0 {
					err = writePad(w, pad(burst), 0)
				}
				burst = 0
				if err == nil {
					err = w.Flush()
				}
				if err != nil {
					s.drop(c)
					return
				}
				s.mu.Lock()
				continue
			}
			s.cond.Wait()
		}
		if tell {
			ack[0] = frameAck
			binary.BigEndian.PutUint64(ack[1:], s.got)
			binary.BigEndian.PutUint64(ack[9:], s.used)
			c.ackR, c.ackC, c.due, c.again = s.got, s.used, false, false
		}
		ping, pong := c.ping, c.pong
		c.ping, c.pong = false, 0
		s.mu.Unlock()
		var err error
		if ping || pong > 0 {
			want := 0
			if ping {
				want = 16 + rand.IntN(240)
			}
			n := max(pong, 16+rand.IntN(48))
			err = writePad(w, n, want)
			burst += n
		}
		if tell && err == nil {
			_, err = w.Write(ack[:])
			burst += len(ack)
		}
		if k != nil && err == nil {
			b := k.buf
			if k.fin {
				b = b[:9]
			}
			_, err = w.Write(b)
			burst += len(b)
			if c.link != nil {
				c.link.up.Add(int64(len(b)))
			}
		}
		if err != nil {
			s.drop(c)
			return
		}
	}
}

// Ping asks the other side for a sign of life on every carrier. One that has not answered the last time is given up.
func (s *Stream) Ping() {
	s.mu.Lock()
	var dead []*carrier
	for _, c := range s.carriers {
		if c.asked {
			dead = append(dead, c)
		} else {
			c.ping, c.asked = true, true
		}
	}
	s.cond.Broadcast()
	s.mu.Unlock()
	for _, c := range dead {
		s.drop(c)
	}
}

func pad(n int) int {
	if n = cellSize - n%cellSize; n < 5 {
		n += cellSize
	}
	return n - 5
}

func writePad(w io.Writer, n, want int) error {
	b := make([]byte, 5+n)
	b[0] = framePad
	binary.BigEndian.PutUint16(b[1:], uint16(n))
	binary.BigEndian.PutUint16(b[3:], uint16(want))
	_, err := w.Write(b)
	return err
}

// look wakes the carriers when something has been on its way for long. It runs only while there is something to wait for.
func (s *Stream) look() {
	if s.watching || len(s.queue) == 0 || s.err != nil {
		return
	}
	s.watching = true
	time.AfterFunc(max(300*time.Millisecond, s.patience()/2), s.watch)
}

func (s *Stream) watch() {
	s.mu.Lock()
	s.watching = false
	if len(s.queue) == 0 || s.err != nil {
		s.mu.Unlock()
		return
	}
	var age time.Duration
	if k := s.queue[0]; !k.first.IsZero() {
		age = time.Since(k.first)
	}
	s.cond.Broadcast()
	s.watching = true
	time.AfterFunc(min(max(300*time.Millisecond, s.patience()/2, age/2), 5*time.Second), s.watch)
	s.mu.Unlock()
	if age > s.patienceNow() && s.onStall != nil {
		s.onStall(age)
	}
}

func (s *Stream) patienceNow() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.patience()
}

// --- in

func (s *Stream) receive(c *carrier) {
	err := s.frames(c)
	if errors.Is(err, errReset) || errors.Is(err, errGone) || errors.Is(err, errFrame) {
		s.kill(err, errors.Is(err, errFrame))
	}
	s.drop(c)
}

func (s *Stream) frames(c *carrier) error {
	if c.greet != nil {
		got, used, err := c.greet(c.r)
		if err != nil {
			return err
		}
		s.mu.Lock()
		s.greeted = true
		s.acked(got, used)
		s.mu.Unlock()
	}
	var h [16]byte
	for {
		kind, err := c.r.ReadByte()
		if err != nil {
			return err
		}
		s.mu.Lock()
		c.asked = false
		s.mu.Unlock()
		switch kind {
		case frameData:
			if _, err := io.ReadFull(c.r, h[:10]); err != nil {
				return err
			}
			b := make([]byte, binary.BigEndian.Uint16(h[8:]))
			if _, err := io.ReadFull(c.r, b); err != nil {
				return err
			}
			if c.link != nil {
				c.link.down.Add(int64(len(b) + headerSize))
			}
			if err := s.take(c, binary.BigEndian.Uint64(h[:]), b, false); err != nil {
				return err
			}
		case frameFin:
			if _, err := io.ReadFull(c.r, h[:8]); err != nil {
				return err
			}
			if err := s.take(c, binary.BigEndian.Uint64(h[:]), nil, true); err != nil {
				return err
			}
		case frameAck:
			if _, err := io.ReadFull(c.r, h[:]); err != nil {
				return err
			}
			if c.link != nil {
				c.link.down.Add(17)
			}
			s.mu.Lock()
			s.acked(binary.BigEndian.Uint64(h[:]), binary.BigEndian.Uint64(h[8:]))
			s.mu.Unlock()
		case framePad:
			if _, err := io.ReadFull(c.r, h[:4]); err != nil {
				return err
			}
			if _, err := c.r.Discard(int(binary.BigEndian.Uint16(h[:]))); err != nil {
				return err
			}
			if want := int(binary.BigEndian.Uint16(h[2:])); want > 0 {
				s.mu.Lock()
				c.pong = min(want, 1024)
				s.cond.Broadcast()
				s.mu.Unlock()
			}
		case frameReset:
			return errReset
		default:
			return errFrame
		}
	}
}

func (s *Stream) take(c *carrier, off uint64, b []byte, fin bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	if off+uint64(len(b)) > s.used+windowMost+chunkSize {
		return errFrame
	}
	_, twice := s.early[off]
	switch {
	case off < s.got || twice || fin && s.finSeen:
		// it came another way already, the other side does not know yet
		c.again = true
		s.cond.Broadcast()
		return nil
	case fin:
		s.finAt, s.finSeen = off, true
	case off == s.got:
		s.put(b)
	default:
		s.early[off] = b
	}
	for {
		b, ok := s.early[s.got]
		if !ok {
			break
		}
		delete(s.early, s.got)
		s.put(b)
	}
	if s.finSeen && !s.eof && s.finAt == s.got {
		s.eof = true
		s.got++
	}
	s.tellSoon()
	s.cond.Broadcast()
	if !s.busy && s.got+s.next > 512<<10 {
		s.busy = true
		if s.onBusy != nil {
			go s.onBusy()
		}
	}
	return nil
}

func (s *Stream) put(b []byte) {
	s.got += uint64(len(b))
	if !s.closing && len(b) > 0 {
		s.ready = append(s.ready, b)
	}
}

// tellSoon collects the news for the other side for a moment.
func (s *Stream) tellSoon() {
	if s.ackSoon {
		return
	}
	s.ackSoon = true
	time.AfterFunc(25*time.Millisecond, func() {
		s.mu.Lock()
		s.ackSoon = false
		for _, c := range s.carriers {
			c.due = true
		}
		s.cond.Broadcast()
		s.mu.Unlock()
	})
}

func (s *Stream) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		if s.closing {
			return 0, net.ErrClosed
		}
		if len(s.ready) > 0 {
			n := copy(p, s.ready[0])
			if s.ready[0] = s.ready[0][n:]; len(s.ready[0]) == 0 {
				s.ready[0] = nil
				s.ready = s.ready[1:]
			}
			before := s.used / (128 << 10)
			s.used += uint64(n)
			if s.used/(128<<10) != before {
				s.cond.Broadcast()
			}
			s.tellSoon()
			return n, nil
		}
		if s.eof {
			return 0, io.EOF
		}
		if s.err != nil {
			return 0, s.err
		}
		s.cond.Wait()
	}
}

type streamAddr struct{}

func (streamAddr) Network() string { return "yolo" }
func (streamAddr) String() string  { return "yolo" }

func (s *Stream) LocalAddr() net.Addr              { return streamAddr{} }
func (s *Stream) RemoteAddr() net.Addr             { return streamAddr{} }
func (s *Stream) SetDeadline(time.Time) error      { return nil }
func (s *Stream) SetReadDeadline(time.Time) error  { return nil }
func (s *Stream) SetWriteDeadline(time.Time) error { return nil }
