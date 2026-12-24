//go:build linux

// yoloserver installs and runs the server of YoloVPN.
//
//	yoloserver install -host 192.0.2.1 [-reality-port 443 -target host:443 -sni host]
//	yoloserver add <name>      one more client, prints its link
//	yoloserver bridge cdn <domain> [port]   a way through networks with a list; the CDN takes it from that port
//	yoloserver bridge sni <site> [port]
//	yoloserver ways [off]      WireGuard, Hysteria 2 and Shadowsocks next to the rest
//	yoloserver door [close]    the server that goes with the app for everybody, prints its link
//	yoloserver uninstall
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	awgtun "github.com/amnezia-vpn/amneziawg-go/v3/tun"
	"golang.org/x/sys/unix"
	"yolovpn/core"
	"yolovpn/core/server"
)

const (
	binary = "/usr/local/bin/yoloserver"
	dir    = "/etc/yolovpn"
	file   = dir + "/server.json"
	unit   = "/etc/systemd/system/yolovpn.service"
	iface  = "yolo0"
)

const service = `[Unit]
Description=YoloVPN server
After=network-online.target docker.service
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/yoloserver run
ExecStopPost=/usr/local/bin/yoloserver down
Restart=always
RestartSec=3
LimitNOFILE=65536
MemoryMax=768M
CPUWeight=50
CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_RAW CAP_NET_BIND_SERVICE
NoNewPrivileges=yes
ProtectSystem=strict
ReadWritePaths=/run /etc/yolovpn
ProtectHome=yes
PrivateTmp=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
StandardOutput=null
StandardError=journal

[Install]
WantedBy=multi-user.target
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "yoloserver install | add <name> | uninstall | run")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "install":
		err = install(os.Args[2:])
	case "add":
		name := "client"
		if len(os.Args) > 2 {
			name = os.Args[2]
		}
		err = add(name)
	case "bridge":
		err = bridge(os.Args[2:])
	case "ways":
		err = ways(os.Args[2:])
	case "door":
		err = door(os.Args[2:])
	case "upgrade":
		// a newer program in place of the one that runs
		var self string
		if self, err = os.Executable(); err == nil {
			if err = place(self); err == nil {
				err = exec.Command("systemctl", "restart", "yolovpn").Run()
			}
		}
	case "run":
		err = run()
	case "down":
		rules(nil, false)
	case "uninstall":
		_ = exec.Command("systemctl", "disable", "--now", "yolovpn").Run()
		for _, f := range []string{unit, file, dir, binary} {
			_ = os.Remove(f)
		}
		err = exec.Command("systemctl", "daemon-reload").Run()
	default:
		err = errors.New("unknown command")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func load() (*server.Config, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	c := new(server.Config)
	return c, json.Unmarshal(b, c)
}

func save(c *server.Config) error {
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := os.WriteFile(file+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(file+".new", file)
}

func free(network, addr string) bool {
	if network == "udp" {
		c, err := net.ListenPacket("udp4", addr)
		if err == nil {
			c.Close()
		}
		return err == nil
	}
	l, err := net.Listen("tcp4", addr)
	if err == nil {
		l.Close()
	}
	return err == nil
}

func install(args []string) error {
	f := flag.NewFlagSet("install", flag.ExitOnError)
	host := f.String("host", "", "address that clients connect to")
	name := f.String("name", "", "name of the server")
	awgPort := f.Int("awg-port", 0, "UDP port, free one if 0")
	rPort := f.Int("reality-port", 0, "TCP port, 443 or 8443 if 0")
	target := f.String("target", "www.nvidia.com:443", "site that Reality looks like")
	sni := f.String("sni", "", "its name")
	_ = f.Parse(args)
	if os.Geteuid() != 0 {
		return errors.New("root is needed")
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return errors.New("a Linux with systemd is needed")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if _, err := os.Stat(file); err == nil {
		// already a server: a newer program and one more client
		if err := place(self); err != nil {
			return err
		}
		return add("phone")
	}
	if *host == "" {
		return errors.New("-host is needed")
	}
	if *name == "" {
		*name = *host
	}
	if *sni == "" {
		*sni, _, _ = net.SplitHostPort(*target)
	}
	if err := subnetFree("10.77.0.0/24"); err != nil {
		return err
	}
	if *awgPort == 0 {
		for p := 41000 + os.Getpid()%20000; ; p++ {
			if free("udp", ":"+strconv.Itoa(p)) {
				*awgPort = p
				break
			}
		}
	} else if !free("udp", ":"+strconv.Itoa(*awgPort)) {
		return errors.New("the UDP port is in use")
	}
	listen := "0.0.0.0"
	if ip := net.ParseIP(*host); ip != nil && local(ip) {
		listen = *host
	}
	ports := []int{443, 8443, 2053, 2083}
	if *rPort != 0 {
		ports = []int{*rPort}
	}
	*rPort = 0
	for _, p := range ports {
		if free("tcp", net.JoinHostPort(listen, strconv.Itoa(p))) {
			*rPort = p
			break
		}
	}
	c, err := server.NewConfig(*name, *host, *awgPort)
	if err != nil {
		return err
	}
	if *rPort != 0 {
		if err := c.AddReality(listen, *rPort, *target, *sni); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := save(c); err != nil {
		return err
	}
	if err := place(self); err != nil {
		return err
	}
	if b, _ := os.ReadFile("/proc/sys/net/ipv4/ip_forward"); strings.TrimSpace(string(b)) != "1" {
		if err := os.WriteFile("/etc/sysctl.d/90-yolovpn.conf", []byte("net.ipv4.ip_forward=1\n"), 0o644); err != nil {
			return err
		}
		if err := exec.Command("sysctl", "-w", "net.ipv4.ip_forward=1").Run(); err != nil {
			return err
		}
	}
	return add("phone")
}

// bridge adds a way or changes it. The phones fetch it on their own.
func bridge(args []string) error {
	if len(args) < 2 {
		return errors.New("bridge cdn <domain> [port] or bridge sni <site> [port]")
	}
	port := 0
	if len(args) > 2 {
		var err error
		if port, err = strconv.Atoi(args[2]); err != nil {
			return err
		}
	}
	c, err := load()
	if err != nil {
		return err
	}
	if err = c.PutBridge(args[0], args[1], port); err != nil {
		return err
	}
	if err = save(c); err != nil {
		return err
	}
	return exec.Command("systemctl", "restart", "yolovpn").Run()
}

func ways(args []string) error {
	if len(args) > 1 || len(args) == 1 && args[0] != "off" {
		return errors.New("ways or ways off")
	}
	c, err := load()
	if err != nil {
		return err
	}
	for _, kind := range server.Ways {
		if len(args) == 1 {
			delete(c.Bridges, kind)
		} else if err := c.PutBridge(kind, "", 0); err != nil {
			return err
		} else {
			fmt.Println(kind, c.Bridges[kind].Port)
		}
	}
	if err := save(c); err != nil {
		return err
	}
	return exec.Command("systemctl", "restart", "yolovpn").Run()
}

func door(args []string) error {
	if len(args) > 1 || len(args) == 1 && args[0] != "close" {
		return errors.New("door or door close")
	}
	c, err := load()
	if err != nil {
		return err
	}
	link := ""
	if len(args) == 1 {
		c.CloseDoor()
	} else {
		s, err := c.OpenDoor()
		if err != nil {
			return err
		}
		if link, err = core.Bundle([]core.Server{*s}); err != nil {
			return err
		}
	}
	if err := save(c); err != nil {
		return err
	}
	if err := exec.Command("systemctl", "restart", "yolovpn").Run(); err != nil {
		return err
	}
	if link != "" {
		fmt.Println(link)
	}
	return nil
}

func place(self string) error {
	if self != binary {
		in, err := os.Open(self)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(binary+".new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			return err
		}
		if _, err = io.Copy(out, in); err == nil {
			err = out.Close()
		}
		if err == nil {
			err = os.Rename(binary+".new", binary)
		}
		if err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(unit), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(unit, []byte(service), 0o644); err != nil {
		return err
	}
	_ = exec.Command("systemctl", "daemon-reload").Run()
	return exec.Command("systemctl", "enable", "yolovpn").Run()
}

// add prints the link of a new client. The server does not keep it.
func add(name string) error {
	c, err := load()
	if err != nil {
		return err
	}
	k, err := c.AddClient(name)
	if err != nil {
		return err
	}
	if err := save(c); err != nil {
		return err
	}
	if out, err := exec.Command("systemctl", "restart", "yolovpn").CombinedOutput(); err != nil {
		return fmt.Errorf("the service does not start: %s", out)
	}
	link, err := core.Bundle([]core.Server{*k})
	if err != nil {
		return err
	}
	fmt.Println(link)
	return nil
}

func local(ip net.IP) bool {
	as, _ := net.InterfaceAddrs()
	for _, a := range as {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}
	return false
}

func subnetFree(s string) error {
	p := netip.MustParsePrefix(s)
	as, _ := net.InterfaceAddrs()
	for _, a := range as {
		if o, err := netip.ParsePrefix(a.String()); err == nil && o.Overlaps(p) {
			return errors.New(s + " is in use on this server")
		}
	}
	return nil
}

func run() error {
	c, err := load()
	if err != nil {
		return err
	}
	if c.Subnet == "10.77.0.1/24" {
		// up to 0.5.1 there were no phones that join
		c.Subnet = "10.77.0.1/16"
	}
	t, err := awgtun.CreateTUN(iface, 1280)
	if err != nil {
		return err
	}
	d, err := c.Device(t)
	if err != nil {
		return err
	}
	defer d.Close()
	for _, a := range [][]string{{"ip", "addr", "replace", c.Subnet, "dev", iface}, {"ip", "link", "set", iface, "up"}} {
		if out, err := exec.Command(a[0], a[1:]...).CombinedOutput(); err != nil {
			return fmt.Errorf("%v: %s", a, out)
		}
	}
	rules(nil, false)
	if err := rules(c, true); err != nil {
		return err
	}
	h := server.NewHub(c, d, func() error { return save(c) })
	if c.Reality != nil {
		x, err := c.Xray(server.Private)
		if err != nil {
			return err
		}
		defer x.Close()
		h.Xray = x
	}
	go h.StartBridges()
	lc := net.ListenConfig{Control: func(_, _ string, r syscall.RawConn) error {
		return r.Control(func(fd uintptr) {
			// what waits in the system can't move to another way, so little of it should
			_ = unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_NOTSENT_LOWAT, 128<<10)
		})
	}}
	l, err := lc.Listen(context.Background(), "tcp4", core.SessionAt.String())
	if err != nil {
		return err
	}
	defer l.Close()
	u, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(core.SessionAt))
	if err != nil {
		return err
	}
	defer u.Close()
	_ = u.SetReadBuffer(4 << 20)
	_ = u.SetWriteBuffer(4 << 20)
	at := &net.UDPAddr{Port: core.CallPort}
	if ip := net.ParseIP(c.Host); ip != nil && local(ip) {
		at.IP = ip
	}
	// calls are one way in of several, without the port the others go on
	if calls, err := net.ListenUDP("udp4", at); err == nil {
		defer calls.Close()
		go server.ServeCall(calls, c.AWGPort)
	}
	go h.Serve(l)
	go h.ServeUDP(u)
	go h.Watch()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	select {
	case <-stop:
	case <-d.Wait():
		return errors.New("the tunnel ended")
	}
	return nil
}

// rules lets clients out to the internet and nowhere else: not to this machine's own services on private addresses
// and not to its containers. Only chains named YOLOVPN and jumps for yolo0 are touched.
func rules(c *server.Config, on bool) error {
	const subnet = "10.77.0.0/16"
	ipt := func(args ...string) error {
		out, err := exec.Command("iptables", append([]string{"-w", "5"}, args...)...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("iptables %v: %s", args, out)
		}
		return nil
	}
	if _, err := exec.LookPath("iptables"); err != nil {
		return nftRules(on)
	}
	jumps := [][]string{{"FORWARD", "-i", iface, "-j", "YOLOVPN"},
		{"FORWARD", "-o", iface, "-m", "conntrack", "--ctstate", "RELATED,ESTABLISHED", "-j", "ACCEPT"},
		{"INPUT", "-i", iface, "-j", "YOLOVPN"}}
	nat := []string{"POSTROUTING", "-s", subnet, "!", "-o", iface, "-j", "MASQUERADE"}
	if !on {
		for _, j := range jumps {
			for ipt(append([]string{"-D"}, j...)...) == nil {
			}
		}
		for ipt(append([]string{"-t", "nat", "-D"}, nat...)...) == nil {
		}
		// up to 0.5.1
		nat[2] = "10.77.0.0/24"
		for ipt(append([]string{"-t", "nat", "-D"}, nat...)...) == nil {
		}
		_ = ipt("-F", "YOLOVPN")
		_ = ipt("-X", "YOLOVPN")
		return nil
	}
	at := core.SessionAt
	steps := [][]string{{"-N", "YOLOVPN"}, {"-A", "YOLOVPN", "-p", "tcp", "--dport", "25", "-j", "DROP"}}
	for _, p := range []string{"tcp", "udp"} {
		steps = append(steps, []string{"-A", "YOLOVPN", "-d", at.Addr().String(), "-p", p, "--dport", strconv.Itoa(int(at.Port())), "-j", "ACCEPT"})
	}
	// the public address of this machine is as open to clients as to everyone
	if ip := net.ParseIP(c.Host); ip != nil && ip.To4() != nil {
		steps = append(steps, []string{"-A", "YOLOVPN", "-d", c.Host, "-j", "ACCEPT"},
			// the same ports when Docker has already sent them on to a container
			[]string{"-A", "YOLOVPN", "-m", "conntrack", "--ctstate", "DNAT", "--ctorigdst", c.Host, "-j", "ACCEPT"})
	}
	for _, p := range server.Private {
		if !strings.Contains(p, ":") {
			steps = append(steps, []string{"-A", "YOLOVPN", "-d", p, "-j", "DROP"})
		}
	}
	steps = append(steps, []string{"-A", "YOLOVPN", "-j", "ACCEPT"})
	for _, j := range jumps {
		steps = append(steps, append([]string{"-I"}, j...))
	}
	steps = append(steps, append([]string{"-t", "nat", "-A"}, nat...))
	for _, s := range steps {
		if err := ipt(s...); err != nil {
			return err
		}
	}
	return nil
}

func nftRules(on bool) error {
	_ = exec.Command("nft", "delete", "table", "ip", "yolovpn").Run()
	if !on {
		return nil
	}
	cmd := exec.Command("nft", "-f", "-")
	cmd.Stdin = strings.NewReader(`table ip yolovpn {
 chain forward { type filter hook forward priority 0; iifname "yolo0" tcp dport 25 drop; iifname "yolo0" ip daddr { 0.0.0.0/8, 10.0.0.0/8, 100.64.0.0/10, 127.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12, 192.168.0.0/16, 224.0.0.0/3 } drop; }
 chain input { type filter hook input priority 0; iifname "yolo0" ip daddr 10.77.0.1 meta l4proto { tcp, udp } th dport 7070 accept; iifname "yolo0" ip daddr { 10.0.0.0/8, 100.64.0.0/10, 172.16.0.0/12, 192.168.0.0/16 } drop; }
 chain nat { type nat hook postrouting priority 100; ip saddr 10.77.0.0/16 oifname != "yolo0" masquerade; }
}`)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("nft: %s", out)
	}
	return nil
}
