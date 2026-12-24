package core

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const bundlePrefix = "yolo://"

// Bundle packs servers into a link of this app.
func Bundle(servers []Server) (string, error) {
	j, err := json.Marshal(servers)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	w, _ := zlib.NewWriterLevel(&b, zlib.BestCompression)
	_, _ = w.Write(j)
	_ = w.Close()
	return bundlePrefix + base64.RawURLEncoding.EncodeToString(b.Bytes()), nil
}

func inflate(b []byte) ([]byte, error) {
	r, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(r, 4<<20))
}

func decode64(s string) ([]byte, error) {
	s = strings.TrimRight(strings.Join(strings.Fields(s), ""), "=")
	s = strings.NewReplacer("+", "-", "/", "_").Replace(s)
	return base64.RawURLEncoding.DecodeString(s)
}

func newID(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:6])
}

// Import understands links, WireGuard and AmneziaWG files, keys of Amnezia, and lists of all that.
func Import(text string) ([]Server, error) {
	text = strings.TrimSpace(strings.TrimPrefix(text, "\ufeff"))
	switch {
	case text == "":
		return nil, errors.New("пусто")
	case strings.HasPrefix(text, bundlePrefix):
		b, err := decode64(text[len(bundlePrefix):])
		if err == nil {
			b, err = inflate(b)
		}
		var s []Server
		if err == nil {
			err = json.Unmarshal(b, &s)
		}
		if err != nil {
			return nil, errors.New("ссылка повреждена")
		}
		return checked(s)
	case strings.HasPrefix(text, "vpn://"):
		return importAmnezia(text)
	case strings.Contains(text, "[Interface]"):
		s, err := importConf(text, "")
		if err != nil {
			return nil, err
		}
		return checked([]Server{*s})
	}
	var out []Server
	var last error
	for _, line := range strings.Fields(text) {
		s, err := importLink(line)
		if err != nil {
			last = err
			continue
		}
		out = append(out, *s)
	}
	if len(out) == 0 {
		if b, err := decode64(text); err == nil && strings.Contains(string(b), "://") {
			return Import(string(b))
		}
		if last == nil {
			last = errors.New("не похоже на ссылку или файл VPN")
		}
		return nil, last
	}
	return checked(out)
}

// checked drops what the engines would not take.
func checked(in []Server) ([]Server, error) {
	var out []Server
	var last error = errors.New("нет подходящих серверов")
	for _, s := range in {
		full := s
		fillKeys(&full)
		var links []LinkConf
		for i, l := range s.Links {
			var err error
			switch {
			case l.Kind == "awg" && l.AWG != nil:
				_, err = l.AWG.uapi(l.AWG.Endpoint)
			case l.Kind == "wg" && l.AWG != nil:
				_, err = full.Links[i].AWG.uapi(l.AWG.Endpoint)
			case slices.Contains([]string{"xray", "bridge", "hy2", "ss"}, l.Kind) && len(l.Xray) > 0:
				var x *xrayLink
				if x, err = newXray(l.Xray); err == nil {
					x.Close()
				}
			default:
				err = errors.New("неизвестный протокол")
			}
			if err != nil {
				last = err
				continue
			}
			links = append(links, l)
		}
		if len(links) > 0 && s.ID != "" {
			s.Links = links
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil, last
	}
	return out, nil
}

func importConf(text, name string) (*Server, error) {
	c := &AWGConf{Params: map[string]string{}}
	section := ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			if v, ok := strings.CutPrefix(line, "# Name ="); ok && name == "" {
				name = strings.TrimSpace(v)
			}
			continue
		}
		if strings.HasPrefix(line, "[") {
			if section == "[peer]" && strings.EqualFold(line, "[Peer]") {
				return nil, errors.New("файлы с несколькими [Peer] не поддерживаются")
			}
			section = strings.ToLower(line)
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
		switch k {
		case "privatekey":
			c.PrivateKey = v
		case "address":
			c.Addresses = append(c.Addresses, strings.Split(v, ",")...)
		case "mtu":
			c.MTU, _ = strconv.Atoi(v)
		case "publickey":
			c.PublicKey = v
		case "presharedkey":
			c.Preshared = v
		case "endpoint":
			c.Endpoint = v
		case "persistentkeepalive":
			c.Keepalive, _ = strconv.Atoi(v)
		case "headerprotectionkey":
			if h, err := hexKey(v); err == nil {
				v = h
			}
			c.Params["header_protection_key"] = v
		case "contentpaddingaddition":
			c.Params["content_padding_addition"] = v
		case "randomtrailers":
			c.Params["random_trailers"] = v
		default:
			for _, p := range awgParams {
				if p == k {
					c.Params[k] = v
				}
			}
		}
	}
	host, _, err := net.SplitHostPort(c.Endpoint)
	if err != nil {
		return nil, errors.New("в файле нет адреса сервера (Endpoint)")
	}
	if name == "" {
		name = host
	}
	return &Server{ID: newID(c.PublicKey, c.Endpoint), Name: name, Links: []LinkConf{{Kind: "awg", Name: "AmneziaWG", AWG: c}}}, nil
}

func importAmnezia(text string) ([]Server, error) {
	bad := errors.New("ключ Amnezia повреждён или в нём нет AmneziaWG")
	b, err := decode64(strings.TrimPrefix(text, "vpn://"))
	if err != nil || len(b) < 5 {
		return nil, bad
	}
	if j, err := inflate(b[4:]); err == nil {
		b = j
	}
	var k struct {
		Description string `json:"description"`
		Containers  []map[string]json.RawMessage
	}
	if json.Unmarshal(b, &k) != nil {
		return nil, bad
	}
	var out []Server
	for _, c := range k.Containers {
		for _, p := range []string{"awg", "wireguard"} {
			var proto struct {
				Last string `json:"last_config"`
			}
			var last struct {
				Config string `json:"config"`
			}
			if json.Unmarshal(c[p], &proto) != nil || json.Unmarshal([]byte(proto.Last), &last) != nil {
				continue
			}
			if s, err := importConf(last.Config, k.Description); err == nil {
				out = append(out, *s)
			}
		}
	}
	if len(out) == 0 {
		return nil, bad
	}
	return checked(out)
}

type obj = map[string]any

func importLink(link string) (*Server, error) {
	scheme, _, ok := strings.Cut(link, "://")
	if !ok {
		return nil, errors.New("не похоже на ссылку VPN")
	}
	var o obj
	var name, host string
	kind := "xray"
	var err error
	if scheme == "vmess" {
		o, name, host, err = vmess(link)
	} else {
		var u *url.URL
		if u, err = url.Parse(link); err != nil {
			return nil, errors.New("ссылка повреждена")
		}
		name = u.Fragment
		if scheme == "ss" && u.User == nil {
			// the old form: everything in base64
			b, derr := decode64(u.Host)
			if derr != nil {
				return nil, errors.New("ссылка повреждена")
			}
			if u, err = url.Parse("ss://" + string(b)); err != nil {
				return nil, errors.New("ссылка повреждена")
			}
		}
		host = u.Hostname()
		port, _ := strconv.Atoi(u.Port())
		if host == "" || port == 0 {
			return nil, errors.New("в ссылке нет адреса")
		}
		q := u.Query()
		user := u.User.Username()
		switch scheme {
		case "vless":
			enc := q.Get("encryption")
			if enc == "" {
				enc = "none"
			}
			o = obj{"protocol": "vless", "settings": obj{"address": host, "port": port, "id": user, "encryption": enc, "flow": q.Get("flow")}}
			o["streamSettings"], err = stream(q, host)
		case "trojan":
			if q.Get("security") == "" {
				q.Set("security", "tls")
			}
			o = obj{"protocol": "trojan", "settings": obj{"address": host, "port": port, "password": user}}
			o["streamSettings"], err = stream(q, host)
		case "ss":
			if q.Get("plugin") != "" {
				return nil, errors.New("плагины Shadowsocks не поддерживаются")
			}
			password, has := u.User.Password()
			if !has {
				b, derr := decode64(user)
				if derr != nil {
					return nil, errors.New("ссылка повреждена")
				}
				user, password, _ = strings.Cut(string(b), ":")
			}
			o = obj{"protocol": "shadowsocks", "settings": obj{"address": host, "port": port, "method": user, "password": password}}
			kind = "ss"
		case "hysteria2", "hy2":
			o, err = hysteria(u, q, host, port)
			kind = "hy2"
		default:
			return nil, fmt.Errorf("ссылки %s:// не поддерживаются", scheme)
		}
	}
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(o)
	if err != nil {
		return nil, err
	}
	if name == "" {
		name = host
	}
	return &Server{ID: newID(string(raw)), Name: name, Links: []LinkConf{{Kind: kind, Name: title(o), Xray: raw}}}, nil
}

func hysteria(u *url.URL, q url.Values, host string, port int) (obj, error) {
	auth := u.User.Username()
	if p, ok := u.User.Password(); ok {
		auth += ":" + p
	}
	pin := strings.ToLower(strings.ReplaceAll(q.Get("pinSHA256"), ":", ""))
	if q.Get("insecure") == "1" && pin == "" {
		return nil, errors.New("ссылка отключает проверку сертификата, такой сервер небезопасен")
	}
	password := ""
	switch q.Get("obfs") {
	case "", "none":
	case "salamander":
		password = q.Get("obfs-password")
	default:
		return nil, errors.New("маскировка " + q.Get("obfs") + " не поддерживается")
	}
	return Hysteria(host, port, auth, or(q.Get("sni"), host), pin, password), nil
}

// Hysteria is an outbound of Hysteria 2. pin is the SHA-256 of a certificate that nobody else has signed, password
// that of the mask, both may be empty.
func Hysteria(host string, port int, auth, name, pin, password string) map[string]any {
	t := obj{"serverName": name, "alpn": []string{"h3"}}
	if pin != "" {
		t["pinnedPeerCertSha256"] = pin
	}
	s := obj{"network": "hysteria", "security": "tls", "tlsSettings": t, "hysteriaSettings": obj{"version": 2, "auth": auth}}
	if password != "" {
		s["finalmask"] = Salamander(password)
	}
	return obj{"protocol": "hysteria", "settings": obj{"version": 2, "address": host, "port": port}, "streamSettings": s}
}

// Salamander makes the packets of QUIC look like nothing at all.
func Salamander(password string) map[string]any {
	return obj{"udp": []any{obj{"type": "salamander", "settings": obj{"password": password}}}}
}

func title(o obj) string {
	names := map[string]string{"vless": "VLESS", "trojan": "Trojan", "vmess": "VMess", "shadowsocks": "Shadowsocks", "hysteria": "Hysteria 2"}
	n := names[o["protocol"].(string)]
	if s, ok := o["streamSettings"].(obj); ok && s["security"] == "reality" {
		n += " Reality"
	}
	return n
}

func stream(q url.Values, host string) (obj, error) {
	network := q.Get("type")
	if network == "" || network == "raw" {
		network = "tcp"
	}
	s := obj{"network": network}
	switch network {
	case "tcp":
		if q.Get("headerType") == "http" {
			s["tcpSettings"] = obj{"header": obj{"type": "http", "request": obj{"path": []string{or(q.Get("path"), "/")}, "headers": obj{"Host": []string{or(q.Get("host"), host)}}}}}
		}
	case "ws":
		s["wsSettings"] = obj{"path": or(q.Get("path"), "/"), "host": q.Get("host")}
	case "httpupgrade":
		s["httpupgradeSettings"] = obj{"path": or(q.Get("path"), "/"), "host": q.Get("host")}
	case "grpc":
		s["grpcSettings"] = obj{"serviceName": q.Get("serviceName"), "authority": q.Get("authority"), "multiMode": q.Get("mode") == "multi"}
	case "xhttp", "splithttp":
		x := obj{"path": or(q.Get("path"), "/"), "host": q.Get("host"), "mode": or(q.Get("mode"), "auto")}
		if e := q.Get("extra"); e != "" {
			if !json.Valid([]byte(e)) {
				return nil, errors.New("неверное поле extra")
			}
			x["extra"] = json.RawMessage(e)
		}
		s["network"], s["xhttpSettings"] = "xhttp", x
	default:
		return nil, errors.New("транспорт " + network + " не поддерживается")
	}
	name := or(q.Get("sni"), or(q.Get("host"), host))
	switch sec := q.Get("security"); sec {
	case "", "none":
	case "tls":
		if q.Get("allowInsecure") == "1" {
			return nil, errors.New("ссылка отключает проверку сертификата, такой сервер небезопасен")
		}
		t := obj{"serverName": name, "fingerprint": or(q.Get("fp"), "chrome")}
		if a := q.Get("alpn"); a != "" {
			t["alpn"] = strings.Split(a, ",")
		}
		s["security"], s["tlsSettings"] = sec, t
	case "reality":
		s["security"] = sec
		s["realitySettings"] = obj{"serverName": name, "fingerprint": or(q.Get("fp"), "chrome"), "publicKey": q.Get("pbk"),
			"shortId": q.Get("sid"), "spiderX": q.Get("spx"), "mldsa65Verify": q.Get("pqv")}
	default:
		return nil, errors.New("защита " + sec + " не поддерживается")
	}
	return s, nil
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func vmess(link string) (obj, string, string, error) {
	bad := errors.New("ссылка повреждена")
	b, err := decode64(strings.TrimPrefix(link, "vmess://"))
	if err != nil {
		return nil, "", "", bad
	}
	var raw map[string]any
	if json.Unmarshal(b, &raw) != nil {
		return nil, "", "", bad
	}
	v := func(k string) string {
		if raw[k] == nil {
			return ""
		}
		return fmt.Sprint(raw[k])
	}
	port, _ := strconv.Atoi(v("port"))
	host := v("add")
	if host == "" || port == 0 {
		return nil, "", "", bad
	}
	q := url.Values{"type": {v("net")}, "host": {v("host")}, "path": {v("path")}, "security": {v("tls")}, "sni": {v("sni")}, "fp": {v("fp")}, "alpn": {v("alpn")}, "serviceName": {v("path")}, "headerType": {v("type")}}
	s, err := stream(q, host)
	return obj{"protocol": "vmess", "settings": obj{"address": host, "port": port, "id": v("id"), "security": or(v("scy"), "auto")}, "streamSettings": s}, v("ps"), host, err
}

// Subscribe loads a list of servers. Only HTTPS, and nothing about the phone is told.
func Subscribe(address string) ([]Server, error) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, errors.New("подписка должна начинаться с https://")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "v2ray")
	client := http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" || len(via) > 5 {
			return errors.New("подписка уводит на незащищённый адрес")
		}
		return nil
	}}
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("не удалось загрузить подписку")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("сервер подписки ответил %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	s, err := Import(string(b))
	for i := range s {
		s[i].Source = u.String()
	}
	return s, err
}
