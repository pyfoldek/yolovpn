//go:build linux

// Package mobile is the core as Android sees it.
package mobile

import (
	"encoding/json"
	"net/netip"
	"runtime/debug"

	"yolovpn/core"
)

// Platform is implemented by the service.
type Platform interface {
	OwnerUID(proto int32, src string, srcPort int32, dst string, dstPort int32) int32
	Changed()
	// BindSecond sends a socket through the second network, false if there is none.
	BindSecond(fd int32) bool
}

type platform struct{ p Platform }

func (p platform) OwnerUID(proto int, src, dst netip.AddrPort) int {
	return int(p.p.OwnerUID(int32(proto), src.Addr().String(), int32(src.Port()), dst.Addr().String(), int32(dst.Port())))
}
func (p platform) Changed()               { p.p.Changed() }
func (p platform) BindSecond(fd int) bool { return p.p.BindSecond(int32(fd)) }

type Engine struct{ e *core.Engine }

// Start takes the descriptor over, also when it fails.
func Start(fd int32, config string, p Platform) (*Engine, error) {
	debug.SetGCPercent(50)
	t, err := core.NewTun(int(fd))
	if err != nil {
		return nil, err
	}
	c, err := core.ParseConfig(config)
	if err != nil {
		t.Close()
		return nil, err
	}
	e, err := core.New(t, c, platform{p})
	if err != nil {
		return nil, err
	}
	return &Engine{e}, nil
}

func (e *Engine) Attach(fd int32) error {
	t, err := core.NewTun(int(fd))
	if err != nil {
		return err
	}
	return e.e.Attach(t)
}

func (e *Engine) Update(config string) error {
	c, err := core.ParseConfig(config)
	if err == nil {
		e.e.Update(c)
	}
	return err
}
func (e *Engine) Stop()                                { e.e.Stop() }
func (e *Engine) NetworkChanged()                      { e.e.NetworkChanged() }
func (e *Engine) SetNetwork(id string)                 { e.e.SetNetwork(id) }
func (e *Engine) SetSecond(on bool)                    { e.e.SetSecond(on) }
func (e *Engine) Learned() string                      { return e.e.Learned() }
func (e *Engine) Guests(server, request string) string { return e.e.Guests(server, request) }
func (e *Engine) Bridges(server string) string         { return e.e.Bridges(server) }
func (e *Engine) State() string                        { return e.e.State() }
func (e *Engine) Flows() string                        { return e.e.Flows() }
func (e *Engine) ClearFlows()                          { e.e.ClearFlows() }
func (e *Engine) Check() string                        { return e.e.Check() }

func list(s []core.Server, err error) (string, error) {
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(s)
	return string(b), err
}

func ImportServers(text string) (string, error) { return list(core.Import(text)) }
func Subscribe(url string) (string, error)      { return list(core.Subscribe(url)) }

func Bundle(servers string) (string, error) {
	var s []core.Server
	if err := json.Unmarshal([]byte(servers), &s); err != nil {
		return "", err
	}
	return core.Bundle(s)
}

func Fingerprint(ssh string) (string, error) {
	s := new(core.SSH)
	if err := json.Unmarshal([]byte(ssh), s); err != nil {
		return "", err
	}
	return core.Fingerprint(s)
}

// Installer gives the parts of the server and hears how far it is.
type Installer interface {
	Program(arch string) []byte
	Step(text string)
}

func Provision(ssh string, i Installer) (string, error) {
	s := new(core.SSH)
	if err := json.Unmarshal([]byte(ssh), s); err != nil {
		return "", err
	}
	return list(core.Provision(s, i.Program, i.Step))
}

// Relay returns the way to a server over another machine, as a link of it.
func Relay(server, address string) (string, error) {
	var s core.Server
	if err := json.Unmarshal([]byte(server), &s); err != nil {
		return "", err
	}
	l, err := core.Relay(s, address)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(l)
	return string(b), err
}
