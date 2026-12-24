// Package server is the other end of YoloVPN: AmneziaWG and VLESS Reality in one small program without logs.
package server

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/amnezia-vpn/amneziawg-go/v3/conn"
	"github.com/amnezia-vpn/amneziawg-go/v3/device"
	awgtun "github.com/amnezia-vpn/amneziawg-go/v3/tun"
	"github.com/google/uuid"
	xcore "github.com/xtls/xray-core/core"
	"yolovpn/core"
)

type Config struct {
	Name    string             `json:"name"`
	Host    string             `json:"host"`
	Subnet  string             `json:"subnet"` // the first address is the server
	AWGPort int                `json:"awgPort"`
	AWGKey  string             `json:"awgKey"`
	Params  map[string]string  `json:"params"`
	Reality *Reality           `json:"reality,omitempty"`
	Clients []Client           `json:"clients"`
	Bridges map[string]*Bridge `json:"bridges,omitempty"`
}

type Reality struct {
	Listen     string `json:"listen"`
	Port       int    `json:"port"`
	Target     string `json:"target"` // who answers those that are not clients
	ServerName string `json:"serverName"`
	Key        string `json:"key"`
	ShortID    string `json:"shortId"`
}

type Client struct {
	Name      string `json:"name"`
	PublicKey string `json:"publicKey"`
	Preshared string `json:"preshared"`
	Address   string `json:"address"`
	UUID      string `json:"uuid"`
	// Owner may invite guests. The first client is the one that the server was made for.
	Owner bool `json:"owner,omitempty"`
	Guest bool `json:"guest,omitempty"`
	// Door is the one that everybody comes in by who has no server of their own. It goes with the app.
	Door bool `json:"door,omitempty"`
	// Until is when the access of a guest ends, Limit is how many bytes it has, both without an end if 0
	Until int64 `json:"until,omitempty"`
	Limit int64 `json:"limit,omitempty"`
	Used  int64 `json:"used,omitempty"`
}

// Open says whether the client may still connect.
func (k *Client) Open() bool {
	return (k.Until == 0 || time.Now().Unix() < k.Until) && (k.Limit == 0 || k.Used < k.Limit)
}

func number(from, to int) int {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(to-from+1)))
	if err != nil {
		panic(err)
	}
	return from + int(n.Int64())
}

func random(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

func keyPair() (*ecdh.PrivateKey, error) { return ecdh.X25519().GenerateKey(rand.Reader) }

// NewConfig makes the keys and a look of the packets that no other server has.
func NewConfig(name, host string, awgPort int) (*Config, error) {
	key, err := keyPair()
	if err != nil {
		return nil, err
	}
	// four headers in ranges that do not meet
	p := map[string]string{"jc": strconv.Itoa(number(4, 8)), "jmin": "40", "jmax": strconv.Itoa(number(120, 480)),
		"header_protection_key": hex.EncodeToString(random(32))}
	pad := strconv.Itoa(number(16, 28))
	for i := range 4 {
		p["s"+strconv.Itoa(i+1)] = pad
		from := 100 + i*500_000_000 + number(0, 200_000_000)
		p["h"+strconv.Itoa(i+1)] = fmt.Sprintf("%d-%d", from, from+number(1_000_000, 200_000_000))
	}
	return &Config{Name: name, Host: host, Subnet: "10.77.0.1/24", AWGPort: awgPort, AWGKey: base64.StdEncoding.EncodeToString(key.Bytes()), Params: p}, nil
}

func (c *Config) AddReality(listen string, port int, target, name string) error {
	key, err := keyPair()
	if err != nil {
		return err
	}
	c.Reality = &Reality{Listen: listen, Port: port, Target: target, ServerName: name,
		Key: base64.RawURLEncoding.EncodeToString(key.Bytes()), ShortID: hex.EncodeToString(random(8))}
	return nil
}

// AddClient returns what the client has to know. Its private key is not kept here.
func (c *Config) AddClient(name string) (*core.Server, error) {
	prefix, err := netip.ParsePrefix(c.Subnet)
	if err != nil {
		return nil, err
	}
	used := map[string]bool{prefix.Addr().String(): true}
	for _, k := range c.Clients {
		used[k.Address] = true
	}
	ip := prefix.Masked().Addr().Next()
	for used[ip.String()] {
		ip = ip.Next()
	}
	if !prefix.Contains(ip.Next()) {
		return nil, errors.New("адреса кончились")
	}
	key, err := keyPair()
	if err != nil {
		return nil, err
	}
	own, err := privateKey(c.AWGKey, base64.StdEncoding)
	if err != nil {
		return nil, err
	}
	k := Client{Name: name, PublicKey: base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()),
		Preshared: base64.StdEncoding.EncodeToString(random(32)), Address: ip.String(), UUID: uuid.NewString()}
	c.Clients = append(c.Clients, k)
	public := base64.StdEncoding.EncodeToString(own.PublicKey().Bytes())
	s := &core.Server{ID: hex.EncodeToString(random(6)), Name: c.Name, Links: []core.LinkConf{{Kind: "awg", Name: "AmneziaWG", AWG: &core.AWGConf{
		PrivateKey: base64.StdEncoding.EncodeToString(key.Bytes()), Addresses: []string{k.Address + "/32"}, PublicKey: public,
		Preshared: k.Preshared, Endpoint: net.JoinHostPort(c.Host, strconv.Itoa(c.AWGPort)), Params: c.Params}}}}
	l, err := c.realityLink(&k)
	if err != nil {
		return nil, err
	}
	s.Links = append(s.Links, l...)
	return s, nil
}

func (c *Config) realityLink(k *Client) ([]core.LinkConf, error) {
	r := c.Reality
	if r == nil {
		return nil, nil
	}
	rk, err := privateKey(r.Key, base64.RawURLEncoding)
	if err != nil {
		return nil, err
	}
	out, _ := json.Marshal(map[string]any{"protocol": "vless",
		"settings": map[string]any{"address": c.Host, "port": r.Port, "id": k.UUID, "encryption": "none", "flow": "xtls-rprx-vision-udp443"},
		"streamSettings": map[string]any{"network": "tcp", "security": "reality", "realitySettings": map[string]any{
			"serverName": r.ServerName, "fingerprint": "chrome", "shortId": r.ShortID,
			"publicKey": base64.RawURLEncoding.EncodeToString(rk.PublicKey().Bytes())}}})
	return []core.LinkConf{{Kind: "xray", Name: "VLESS Reality", Xray: out}}, nil
}

// OpenDoor is for the app: a server that works for whoever has it. AmneziaWG is not in it, as its keys are for one
// phone at a time. Asking again gives the same one, so the phones that have it go on.
func (c *Config) OpenDoor() (*core.Server, error) {
	i := slices.IndexFunc(c.Clients, func(k Client) bool { return k.Door })
	if i < 0 {
		if _, err := c.AddClient("door"); err != nil {
			return nil, err
		}
		i = len(c.Clients) - 1
		c.Clients[i].Door = true
	}
	k := &c.Clients[i]
	l, err := c.realityLink(k)
	if err != nil {
		return nil, err
	}
	return &core.Server{ID: "door", Name: "Встроенный", Token: k.Preshared, Links: append(l, c.links(k)...)}, nil
}

// CloseDoor turns away everybody who came by it.
func (c *Config) CloseDoor() {
	c.Clients = slices.DeleteFunc(c.Clients, func(k Client) bool { return k.Door })
}

func privateKey(s string, e *base64.Encoding) (*ecdh.PrivateKey, error) {
	b, err := e.DecodeString(s)
	if err != nil {
		return nil, err
	}
	return ecdh.X25519().NewPrivateKey(b)
}

func hexed(s string) string {
	b, _ := base64.StdEncoding.DecodeString(s)
	return hex.EncodeToString(b)
}

func (k *Client) peer() string {
	return fmt.Sprintf("public_key=%s\npreshared_key=%s\nallowed_ip=%s/32\n", hexed(k.PublicKey), hexed(k.Preshared), k.Address)
}

// Device runs the AmneziaWG side on a tun.
func (c *Config) Device(t awgtun.Device) (*device.Device, error) {
	d := device.NewDevice(t, conn.NewDefaultBind(), device.NewLogger(device.LogLevelSilent, ""))
	var b strings.Builder
	fmt.Fprintf(&b, "private_key=%s\nlisten_port=%d\n", hexed(c.AWGKey), c.AWGPort)
	for k, v := range c.Params {
		fmt.Fprintf(&b, "%s=%s\n", k, v)
	}
	b.WriteString("replace_peers=true\n")
	for _, k := range c.Clients {
		if k.Open() {
			b.WriteString(k.peer())
		}
	}
	err := d.IpcSet(b.String())
	if err == nil {
		err = d.Up()
	}
	if err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

// Private networks of the server are not for the clients.
var Private = []string{"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.168.0.0/16",
	"224.0.0.0/3", "::1/128", "fc00::/7", "fe80::/10", "ff00::/8"}

// Xray runs the Reality side.
func (c *Config) Xray(closed []string) (*xcore.Instance, error) {
	r := c.Reality
	var users []any
	for _, k := range c.Clients {
		if k.Open() {
			users = append(users, map[string]any{"id": k.UUID, "flow": "xtls-rprx-vision", "email": k.Address})
		}
	}
	j, _ := json.Marshal(map[string]any{
		"log":    map[string]any{"loglevel": "none", "access": "none"},
		"stats":  map[string]any{},
		"policy": map[string]any{"levels": map[string]any{"0": map[string]any{"statsUserUplink": true, "statsUserDownlink": true}}},
		"inbounds": []any{map[string]any{"tag": inboundTag, "listen": r.Listen, "port": r.Port, "protocol": "vless",
			"settings": map[string]any{"clients": users, "decryption": "none"},
			"streamSettings": map[string]any{"network": "tcp", "security": "reality", "realitySettings": map[string]any{
				"target": r.Target, "serverNames": []string{r.ServerName}, "privateKey": r.Key, "shortIds": []string{r.ShortID}}}}},
		"outbounds": []any{map[string]any{"protocol": "freedom", "settings": freedom(closed)}},
	})
	return startXray(j)
}

// mail between servers: nobody but those who send spam wants it from a VPN.
const mail = 25

// freedom goes out to the world, and to nothing that is closed but the sessions.
func freedom(closed []string) map[string]any {
	f := map[string]any{"domainStrategy": "UseIPv4"}
	if len(closed) > 0 {
		f["firewall"] = []any{map[string]any{"action": "allow", "ip": []string{core.SessionAt.Addr().String()}, "port": int(core.SessionAt.Port())},
			map[string]any{"action": "block", "ip": closed}, map[string]any{"action": "block", "port": mail}, map[string]any{"action": "allow"}}
	}
	return f
}
