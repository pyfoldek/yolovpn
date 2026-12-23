package core

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"

	"github.com/xtls/xray-core/app/dispatcher"
	applog "github.com/xtls/xray-core/app/log"
	"github.com/xtls/xray-core/app/policy"
	"github.com/xtls/xray-core/app/proxyman"
	_ "github.com/xtls/xray-core/app/proxyman/outbound"
	clog "github.com/xtls/xray-core/common/log"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/serial"
	xcore "github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/infra/conf"
)

// xrayLink is one outbound of Xray: VLESS with Reality, Trojan, VMess or Shadowsocks.
type xrayLink struct{ inst *xcore.Instance }

func newXray(outbound json.RawMessage) (*xrayLink, error) {
	var o conf.OutboundDetourConfig
	if err := json.Unmarshal(outbound, &o); err != nil {
		return nil, err
	}
	out, err := o.Build()
	if err != nil {
		return nil, err
	}
	inst, err := xcore.New(&xcore.Config{
		App: []*serial.TypedMessage{
			serial.ToTypedMessage(&applog.Config{ErrorLogType: applog.LogType_None, AccessLogType: applog.LogType_None, ErrorLogLevel: clog.Severity_Error}),
			serial.ToTypedMessage(&dispatcher.Config{}),
			serial.ToTypedMessage(&policy.Config{}),
			serial.ToTypedMessage(&proxyman.OutboundConfig{}),
		},
		Outbound: []*xcore.OutboundHandlerConfig{out},
	})
	if err != nil {
		return nil, err
	}
	if err = inst.Start(); err != nil {
		return nil, err
	}
	return &xrayLink{inst}, nil
}

func (l *xrayLink) DialTCP(_ context.Context, to netip.AddrPort) (net.Conn, error) {
	// the connection outlives the context of the one that opens it
	return xcore.Dial(context.Background(), l.inst, xnet.TCPDestination(xnet.IPAddress(to.Addr().AsSlice()), xnet.Port(to.Port())))
}
func (l *xrayLink) DialUDP(context.Context) (net.PacketConn, error) {
	return xcore.DialUDP(context.Background(), l.inst)
}
func (l *xrayLink) Rebind() {}
func (l *xrayLink) Close()  { _ = l.inst.Close() }
