package core

import (
	"encoding/base64"
	"strings"
	"testing"
)

const awgFile = `[Interface]
PrivateKey = AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAEE=
Address = 10.8.0.2/32, fd00::2/128
Jc = 4
S1 = 20
H1 = 5-10
[Peer]
PublicKey = AQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAEE=
Endpoint = 192.0.2.1:51820
AllowedIPs = 0.0.0.0/0
`

func TestImport(t *testing.T) {
	vless := "vless://b831381d-6324-4d53-ad4f-8cda48b30811@192.0.2.1:443?security=reality&sni=example.com&pbk=AQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAEE&sid=ab&flow=xtls-rprx-vision&type=tcp#%D0%94%D0%BE%D0%BC"
	ss := "ss://" + base64.RawURLEncoding.EncodeToString([]byte("chacha20-ietf-poly1305:secret")) + "@192.0.2.1:8388#ss"
	vm := "vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"add":"192.0.2.1","port":"443","id":"b831381d-6324-4d53-ad4f-8cda48b30811","net":"ws","tls":"tls","ps":"vm","path":"/x"}`))
	xh := "vless://b831381d-6324-4d53-ad4f-8cda48b30811@192.0.2.1:443?security=tls&type=xhttp&path=%2Fa&host=example.com#x"
	tr := "trojan://pass@192.0.2.1:443?sni=example.com#t"
	for in, want := range map[string]int{awgFile: 1, vless: 1, ss: 1, vm: 1, xh: 1, tr: 1, strings.Join([]string{vless, ss, vm, xh, tr}, "\n"): 5,
		base64.StdEncoding.EncodeToString([]byte(vless + "\n" + ss)): 2} {
		s, err := Import(in)
		if err != nil || len(s) != want {
			t.Fatalf("%.40s: %v %v", in, s, err)
		}
		b, _ := Bundle(s)
		if back, err := Import(b); err != nil || len(back) != want || back[0].ID != s[0].ID {
			t.Fatal(back, err)
		}
	}
	if s, _ := Import(vless); s[0].Name != "Дом" {
		t.Error(s[0].Name)
	}
	for _, bad := range []string{"", "hello", "http://x", "yolo://zz", "vpn://AAAA", "vless://x", "trojan://p@h:443?allowInsecure=1", strings.Replace(awgFile, "Jc = 4", "Jc = 4\nI1 = <bad", 1)[:80]} {
		if s, err := Import(bad); err == nil {
			t.Errorf("%q: %v", bad, s)
		}
	}
}
