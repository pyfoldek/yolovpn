package server

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	xcore "github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/infra/conf"
	"yolovpn/core"
)

// Bridge is a way in for networks with a list: over a storage of files, over a CDN, or straight and under the name of
// a site that is on the list. A storage and a CDN see what they carry, so VLESS encrypts it on its own.
// Guests don't get the storage: its key goes with the link.
// The other protocols of the server, see ways.go, are kept in the same way.
type Bridge struct {
	Kind string `json:"kind"` // s3 | cdn | sni, or wg | hy2 | ss
	UUID string `json:"uuid"` // of the server itself, for trying it out
	// Key and Pass are the two halves of the encryption, Pass is for the phone
	Key  string `json:"key"`
	Pass string `json:"pass"`

	Endpoint string `json:"endpoint,omitempty"`
	Region   string `json:"region,omitempty"`
	Bucket   string `json:"bucket,omitempty"`
	Virtual  bool   `json:"virtual,omitempty"` // the bucket is in the name of the host
	Access   string `json:"access,omitempty"`
	Secret   string `json:"secret,omitempty"`
	Folder   string `json:"folder,omitempty"`

	Host string `json:"host,omitempty"` // of the CDN, or the site
	Port int    `json:"port,omitempty"` // where the CDN or the phone comes for it
	Path string `json:"path,omitempty"` // for the site it is the short ID
	Get  bool   `json:"get,omitempty"`  // the CDN passes nothing but GET
	Cert string `json:"cert,omitempty"` // of Hysteria
}

func word(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func newBridge(kind string) (*Bridge, error) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	b64 := base64.RawURLEncoding.EncodeToString
	u := word(16)
	return &Bridge{Kind: kind, Key: b64(k.Bytes()), Pass: b64(k.PublicKey().Bytes()),
		UUID: u[:8] + "-" + u[8:12] + "-4" + u[13:16] + "-a" + u[17:20] + "-" + u[20:]}, nil
}

// Store understands the address of a bucket in both of its forms.
func (b *Bridge) store(address, access, secret string) error {
	address = strings.TrimSpace(address)
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return errors.New("нужен адрес бакета, например https://имя.hb.ru-msk.vkcloud-storage.ru")
	}
	host := u.Host
	if b.Bucket = strings.Trim(u.Path, "/"); b.Bucket == "" {
		var ok bool
		if b.Bucket, host, ok = strings.Cut(u.Host, "."); !ok || !strings.Contains(host, ".") {
			return errors.New("в адресе нет имени бакета")
		}
		b.Virtual = true
	}
	b.Endpoint = "https://" + host
	b.Region = region(host)
	b.Access, b.Secret = strings.TrimSpace(access), strings.TrimSpace(secret)
	if b.Access == "" || b.Secret == "" {
		return errors.New("нужны оба ключа")
	}
	b.Folder = word(6)
	return nil
}

func region(host string) string {
	if strings.HasSuffix(host, "yandexcloud.net") {
		return "ru-central1"
	}
	for _, p := range strings.Split(host, ".") {
		// ru-msk, ru-1, eu-central-1
		if len(p) > 3 && p[2] == '-' && p != "vkcloud-storage" {
			return p
		}
	}
	return "us-east-1"
}

// free says whether asking the storage costs nothing. The others are asked less often: they bill every question.
func (b *Bridge) free() bool { return strings.HasSuffix(b.Endpoint, ".vkcloud-storage.ru") }

func (b *Bridge) stream(client bool) map[string]any {
	if b.Kind == "sni" {
		r := map[string]any{"target": b.Host + ":443", "serverNames": []string{b.Host}, "privateKey": b.Key, "shortIds": []string{b.Path}}
		if client {
			r = map[string]any{"serverName": b.Host, "fingerprint": "chrome", "shortId": b.Path, "publicKey": b.Pass}
		}
		return map[string]any{"network": "tcp", "security": "reality", "realitySettings": r}
	}
	if b.Kind == "s3" {
		x := map[string]any{"service": "s3", "remoteFolder": b.Folder, "secrets": []string{b.Access, b.Secret},
			"s3": map[string]any{"endpoint": b.Endpoint, "region": b.Region, "bucket": b.Bucket, "pathStyle": !b.Virtual}}
		if !client {
			x["segmentBytes"], x["concurrency"] = 1<<20, 12
			x["pollIntervalMs"], x["maxPollIntervalMs"] = 50, 150
			if !b.free() {
				x["pollIntervalMs"], x["maxPollIntervalMs"] = 200, 5000
			}
		}
		s := map[string]any{"network": "xdrive", "xdriveSettings": x}
		if strings.HasPrefix(b.Endpoint, "https://") {
			s["security"] = "tls"
			host, _ := b.place()
			s["tlsSettings"] = map[string]any{"serverName": host, "fingerprint": "chrome"}
		}
		return s
	}
	x := map[string]any{"path": b.Path, "mode": "packet-up"}
	if b.Get {
		x["uplinkHTTPMethod"], x["uplinkDataPlacement"] = "GET", "header"
		x["serverMaxHeaderBytes"] = 32 << 10
		x["scMaxEachPostBytes"] = 3000
		x["scMaxBufferedPosts"] = 512
		x["scMinPostsIntervalMs"] = 5
	}
	s := map[string]any{"network": "xhttp", "xhttpSettings": x}
	if client {
		x["host"] = b.Host
		s["security"] = "tls"
		s["tlsSettings"] = map[string]any{"serverName": b.Host, "fingerprint": "chrome", "alpn": []string{"h2", "http/1.1"}}
	}
	return s
}

// place is the host of the storage that is really called.
func (b *Bridge) place() (string, int) {
	u, err := url.Parse(b.Endpoint)
	if err != nil {
		return "", 0
	}
	port, _ := strconv.Atoi(u.Port())
	if port == 0 {
		port = 443
	}
	if b.Virtual {
		return b.Bucket + "." + u.Hostname(), port
	}
	return u.Hostname(), port
}

// Link is what a client with this UUID gets. address is that of the server.
func (b *Bridge) Link(address, id string) core.LinkConf {
	if b.extra() {
		return b.wayLink(address, id)
	}
	name := "Хранилище"
	host, port := b.place()
	set := map[string]any{"id": id, "encryption": "mlkem768x25519plus.native.0rtt." + b.Pass}
	switch b.Kind {
	case "cdn":
		name, host, port = "CDN", b.Host, 443
	case "sni":
		name, host, port = "Под "+b.Host, address, b.Port
		set["encryption"], set["flow"] = "none", "xtls-rprx-vision-udp443"
	}
	set["address"], set["port"] = host, port
	return core.LinkConf{Kind: "bridge", Name: name, Xray: must(map[string]any{"protocol": "vless", "settings": set, "streamSettings": b.stream(true)})}
}

func (b *Bridge) flow() string {
	if b.Kind == "sni" {
		return "xtls-rprx-vision"
	}
	return ""
}

// fits: the storage is for the owner, and the keys of WireGuard are for one phone at a time.
func (b *Bridge) fits(k *Client) bool {
	if k.Joined {
		return b.Kind == "wg"
	}
	return k.UUID != "" && (b.Kind != "s3" || k.Owner) && (b.Kind != "wg" || !k.Door)
}

func (b *Bridge) lets(k *Client) bool { return k.Open() && b.fits(k) }

// start runs the server's end. A bridge has an Xray of its own, so nothing else has to stop for it.
func (b *Bridge) start(listen string, closed []string, clients []Client) (*xcore.Instance, error) {
	if b.Kind == "s3" {
		// it listens to the storage and to no port
		listen = "127.0.0.1"
	}
	port := b.Port
	if port == 0 {
		port = 1
	}
	decryption := "none"
	if b.Kind != "sni" {
		decryption = "mlkem768x25519plus.native.600s." + b.Key
	}
	in := map[string]any{"protocol": "vless", "streamSettings": b.stream(false)}
	users := []any{map[string]any{"id": b.UUID, "flow": b.flow()}}
	for _, k := range clients {
		if b.lets(&k) {
			users = append(users, map[string]any{"id": k.UUID, "flow": b.flow(), "email": k.Address})
		}
	}
	in["settings"] = map[string]any{"clients": users, "decryption": decryption}
	if b.extra() {
		in = b.inbound(clients)
	}
	in["tag"], in["listen"], in["port"] = inboundTag, listen, port
	return startXray(must(map[string]any{
		"log":       map[string]any{"loglevel": "none", "access": "none"},
		"stats":     map[string]any{},
		"policy":    map[string]any{"levels": map[string]any{"0": map[string]any{"statsUserUplink": true, "statsUserDownlink": true}}},
		"inbounds":  []any{in},
		"outbounds": []any{map[string]any{"protocol": "freedom", "settings": freedom(closed)}},
	}))
}

func startXray(j []byte) (*xcore.Instance, error) {
	var x conf.Config
	if err := json.Unmarshal(j, &x); err != nil {
		return nil, err
	}
	pb, err := x.Build()
	if err != nil {
		return nil, err
	}
	inst, err := xcore.New(pb)
	if err != nil {
		return nil, err
	}
	if err := inst.Start(); err != nil {
		_ = inst.Close()
		return nil, err
	}
	return inst, nil
}

// StartBridges brings up what was set before. One that fails is not a reason to have no server.
func (h *Hub) StartBridges() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, b := range h.conf.Bridges {
		if x, err := b.start(h.listen(), Private, h.conf.Clients); err == nil {
			h.bridges[b.Kind] = x
		} else {
			fmt.Println("bridge", b.Kind, err)
		}
	}
}

func (h *Hub) listen() string { return listenAt(h.conf) }

func listenAt(c *Config) string {
	if c.Reality != nil && c.Reality.Listen != "" {
		return c.Reality.Listen
	}
	return "0.0.0.0"
}

func (h *Hub) unbridge(kind string) {
	if x := h.bridges[kind]; x != nil {
		_ = x.Close()
		delete(h.bridges, kind)
	}
	delete(h.conf.Bridges, kind)
}

type bridgeRequest struct {
	Kind, Address, Access, Secret string
	Port                          int
	Get                           bool
}

// bridge prepares a bridge. What the CDN and the phones were told before stays: the port and the path.
func (c *Config) bridge(q bridgeRequest, listen string) (*Bridge, error) {
	b, err := newBridge(q.Kind)
	if err != nil {
		return nil, err
	}
	switch q.Kind {
	case "s3":
		return b, b.store(q.Address, q.Access, q.Secret)
	case "cdn", "sni":
	case "wg", "hy2", "ss":
		return b, b.prepare(c.Bridges[q.Kind], listen, q.Port)
	default:
		return nil, errors.New("неизвестный мост")
	}
	b.Host = strings.Trim(strings.TrimPrefix(strings.TrimSpace(q.Address), "https://"), "/")
	if b.Host == "" || strings.ContainsAny(b.Host, "/: ") {
		return nil, errors.New("нужен домен, без пути")
	}
	b.Get = q.Get && q.Kind == "cdn"
	if old := c.Bridges[q.Kind]; old != nil {
		b.Port, b.Path, b.UUID, b.Key, b.Pass = old.Port, old.Path, old.UUID, old.Key, old.Pass
	} else {
		b.Path = word(8)
		if q.Kind == "cdn" {
			b.Path = "/" + b.Path + "/"
		}
	}
	if q.Port != 0 {
		b.Port = q.Port
	}
	if b.Port == 0 {
		b.Port, err = originPort(listen)
	}
	return b, err
}

// PutBridge writes a bridge into the configuration, for the command line.
func (c *Config) PutBridge(kind, address string, port int) error {
	b, err := c.bridge(bridgeRequest{Kind: kind, Address: address, Port: port}, listenAt(c))
	if err != nil {
		return err
	}
	if c.Bridges == nil {
		c.Bridges = map[string]*Bridge{}
	}
	c.Bridges[kind] = b
	return nil
}

// links are the bridges that a client may use.
func (c *Config) links(k *Client) []core.LinkConf {
	out := []core.LinkConf{}
	for _, kind := range slices.Sorted(maps.Keys(c.Bridges)) {
		if b := c.Bridges[kind]; b.lets(k) {
			out = append(out, b.Link(c.Host, k.UUID))
		}
	}
	return out
}

// bridge sets a bridge up and goes through it once from here: the storage or the CDN is the same for the phone.
// It is called without the lock: the look takes long.
func (h *Hub) bridge(q bridgeRequest) (note string, err error) {
	h.mu.Lock()
	b, err := h.conf.bridge(q, h.listen())
	if err != nil {
		h.mu.Unlock()
		return "", err
	}
	old := h.conf.Bridges[q.Kind]
	h.unbridge(q.Kind)
	x, err := b.start(h.listen(), Private, h.conf.Clients)
	if err != nil {
		if old != nil {
			if x, e := old.start(h.listen(), Private, h.conf.Clients); e == nil {
				h.bridges[q.Kind], h.conf.Bridges[q.Kind] = x, old
			}
		}
		h.mu.Unlock()
		return "", err
	}
	h.bridges[q.Kind], h.conf.Bridges[q.Kind] = x, b
	err = h.save()
	h.mu.Unlock()
	if err != nil {
		return "", err
	}
	bad := core.Try(context.Background(), b.Link(h.conf.Host, b.UUID).Xray, 30*time.Second)
	if bad == nil {
		return "", nil
	}
	switch q.Kind {
	case "s3":
		h.mu.Lock()
		h.unbridge(q.Kind)
		_ = h.save()
		h.mu.Unlock()
		return "", errors.New("хранилище не ответило: проверь адрес бакета, ключи и право записи")
	case "sni":
		return "Под этим именем не получилось соединиться, попробуй другой сайт", nil
	}
	return fmt.Sprintf("CDN пока не доходит до сервера. Источник: http://%s:%d, кеширование выключить. Если CDN пропускает только GET, включи переключатель", h.conf.Host, b.Port), nil
}

func originPort(ip string) (int, error) {
	for _, p := range []int{2083, 2053, 2087, 2096, 8880, 8008} {
		if l, err := net.Listen("tcp4", fmt.Sprintf("%s:%d", ip, p)); err == nil {
			_ = l.Close()
			return p, nil
		}
	}
	return 0, errors.New("на сервере нет свободного порта для моста")
}

func must(v any) []byte {
	j, _ := json.Marshal(v)
	return j
}
