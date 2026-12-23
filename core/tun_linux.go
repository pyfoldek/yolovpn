package core

import (
	"os"
	"sync"

	"golang.org/x/sys/unix"
)

// fdTun is the tun of a VpnService. It owns the descriptor.
type fdTun struct {
	fd   int
	file *os.File
	mu   sync.RWMutex
	gone bool
}

func NewTun(fd int) (*fdTun, error) {
	if err := unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	return &fdTun{fd: fd, file: os.NewFile(uintptr(fd), "tun")}, nil
}

func (t *fdTun) Start() error          { return nil }
func (t *fdTun) Name() (string, error) { return "tun", nil }
func (t *fdTun) Index() (int, error)   { return 0, nil }
func (t *fdTun) ReadPacket(b []byte) ([]byte, error) {
	n, err := t.file.Read(b)
	return b[:max(n, 0)], err
}
func (t *fdTun) WritePacket(header, payload []byte) error {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.gone {
		return os.ErrClosed
	}
	parts := [][]byte{header, payload}
	if len(payload) == 0 {
		parts = parts[:1]
	}
	for {
		if _, err := unix.Writev(t.fd, parts); err != unix.EINTR {
			return err
		}
	}
}
func (t *fdTun) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.gone {
		return nil
	}
	t.gone = true
	return t.file.Close()
}
