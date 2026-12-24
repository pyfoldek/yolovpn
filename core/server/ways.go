package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xtls/xray-core/proxy/hysteria/account"
	"github.com/xtls/xray-core/proxy/shadowsocks_2022"
	"github.com/xtls/xray-core/proxy/vless"
	"github.com/xtls/xray-core/proxy/wireguard"
	"google.golang.org/protobuf/proto"
	"yolovpn/core"
)

// Ways are the protocols next to AmneziaWG and Reality. WireGuard is plain and known to every filter, Hysteria 2 is
// QUIC behind a mask and good in bad networks, Shadowsocks looks like noise.
var Ways = []string{"wg", "hy2", "ss"}

const ssMethod = "2022-blake3-aes-256-gcm"

func (b *Bridge) extra() bool { return slices.Contains(Ways, b.Kind) }

// prepare makes the keys, or keeps those that the phones have.
func (b *Bridge) prepare(old *Bridge, listen string, port int) error {
	if old != nil {
		*b = *old
	} else {
		switch b.Kind {
		case "wg":
			key, err := keyPair()
			if err != nil {
				return err
			}
			b.Key = base64.StdEncoding.EncodeToString(key.Bytes())
			b.Pass = base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())
		case "ss":
			b.Key, b.Pass = base64.StdEncoding.EncodeToString(random(32)), ""
		case "hy2":
			b.Host, b.Pass = "www.example.com", word(16)
			if err := b.certify(); err != nil {
				return err
			}
		}
	}
	if port != 0 {
		b.Port = port
	}
	if b.Port != 0 {
		return nil
	}
	var err error
	b.Port, err = wayPort(b.Kind, listen)
	return err
}

func wayPort(kind, ip string) (int, error) {
	for _, p := range map[string][]int{"wg": {51820, 51821, 1194, 4500}, "hy2": {443, 8443, 2053, 2096}, "ss": {8388, 9443, 2087, 2096}}[kind] {
		at := net.JoinHostPort(ip, strconv.Itoa(p))
		if kind != "wg" {
			l, err := net.Listen("tcp4", at)
			if err == nil {
				_ = l.Close()
			} else if kind == "ss" {
				continue
			}
		}
		// Shadowsocks takes both
		l, err := net.ListenPacket("udp4", at)
		if err == nil {
			_ = l.Close()
			return p, nil
		}
	}
	return 0, errors.New("на сервере нет свободного порта для " + kind)
}

func (b *Bridge) certify() error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	from := time.Now().Add(-24 * time.Hour)
	t := &x509.Certificate{SerialNumber: big.NewInt(from.UnixNano()), Subject: pkix.Name{CommonName: b.Host}, DNSNames: []string{b.Host},
		NotBefore: from, NotAfter: from.AddDate(20, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return err
	}
	k, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	b.Cert = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	b.Key = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k}))
	return nil
}

func (b *Bridge) pin() string {
	p, _ := pem.Decode([]byte(b.Cert))
	if p == nil {
		return ""
	}
	h := sha256.Sum256(p.Bytes)
	return hex.EncodeToString(h[:])
}

// ssKey is the part of the key that is the client's own.
func ssKey(id string) string {
	h := sha256.Sum256([]byte("yolovpn shadowsocks " + id))
	return base64.StdEncoding.EncodeToString(h[:])
}

func (b *Bridge) wayLink(address, id string) core.LinkConf {
	switch b.Kind {
	case "wg":
		// the phone adds its own keys, they are not known here
		return core.LinkConf{Kind: "wg", Name: "WireGuard", AWG: &core.AWGConf{PublicKey: b.Pass, Endpoint: net.JoinHostPort(address, strconv.Itoa(b.Port))}}
	case "hy2":
		return core.LinkConf{Kind: "hy2", Name: "Hysteria 2", Xray: must(core.Hysteria(address, b.Port, id, b.Host, b.pin(), b.Pass))}
	}
	return core.LinkConf{Kind: "ss", Name: "Shadowsocks", Xray: must(map[string]any{"protocol": "shadowsocks", "settings": map[string]any{
		"address": address, "port": b.Port, "method": ssMethod, "password": b.Key + ":" + ssKey(id)}})}
}

func (b *Bridge) account(k *Client) proto.Message {
	switch b.Kind {
	case "wg":
		return &wireguard.PeerConfig{PublicKey: hexed(k.PublicKey), PreSharedKey: hexed(k.Preshared), AllowedIps: []string{k.Address + "/32"}}
	case "hy2":
		return &account.Account{Auth: k.UUID}
	case "ss":
		return &shadowsocks_2022.Account{Key: ssKey(k.UUID)}
	}
	return &vless.Account{Id: k.UUID, Flow: b.flow()}
}

func (b *Bridge) inbound(clients []Client) map[string]any {
	var users []any
	for _, k := range clients {
		if !b.lets(&k) {
			continue
		}
		u := map[string]any{"email": k.Address}
		switch b.Kind {
		case "wg":
			u["publicKey"], u["preSharedKey"], u["allowedIPs"] = k.PublicKey, k.Preshared, []string{k.Address + "/32"}
		case "hy2":
			u["auth"] = k.UUID
		case "ss":
			u["password"] = ssKey(k.UUID)
		}
		users = append(users, u)
	}
	switch b.Kind {
	case "wg":
		return map[string]any{"protocol": "wireguard", "settings": map[string]any{"secretKey": b.Key, "mtu": 1280, "peers": users}}
	case "hy2":
		return map[string]any{"protocol": "hysteria", "settings": map[string]any{"version": 2, "users": append(users, map[string]any{"auth": b.UUID, "email": "self"})},
			"streamSettings": map[string]any{"network": "hysteria", "security": "tls", "hysteriaSettings": map[string]any{"version": 2}, "finalmask": core.Salamander(b.Pass),
				"tlsSettings": map[string]any{"alpn": []string{"h3"}, "certificates": []any{map[string]any{"certificate": lines(b.Cert), "key": lines(b.Key)}}}}}
	}
	// without a single user it would be another kind of server
	return map[string]any{"protocol": "shadowsocks", "settings": map[string]any{"method": ssMethod, "password": b.Key, "network": "tcp,udp",
		"clients": append(users, map[string]any{"password": ssKey(b.UUID), "email": "self"})}}
}

func lines(s string) []string { return strings.Split(strings.TrimSpace(s), "\n") }
