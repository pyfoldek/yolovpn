// Package core routes the connections of every app to the room it lives in.
package core

import "encoding/json"

// Config is everything the engine needs to know. It is handed over as JSON.
type Config struct {
	Servers  []Server          `json:"servers"`
	Rooms    []Room            `json:"rooms"`
	Apps     map[string]string `json:"apps"`    // uid -> room id
	Default  string            `json:"default"` // room of the apps that are in none
	DNS      DNSConfig         `json:"dns"`
	Backup   *DNSConfig        `json:"backup,omitempty"` // asked through the tunnel when the DNS is down
	Twin     string            `json:"twin"`             // the second network: "off", "guard" or "sum"
	Block    []string          `json:"block"`            // domains, with everything under them
	Allow    []string          `json:"allow"`            // exceptions
	Trackers bool              `json:"trackers"`
	// Traps answers for blocked names instead of denying that they exist.
	Traps bool `json:"traps,omitempty"`
	// Prefer is "auto", "speed" (AmneziaWG first), "stealth" (Reality first), "call" or "bridge".
	Prefer string `json:"prefer"`
	// Bypass is the bridge that Prefer "bridge" means: "cdn" or "sni".
	Bypass string `json:"bypass,omitempty"`
	// Local sends Russian sites past the VPN, from the rooms that lead through a server.
	Local bool `json:"local,omitempty"`
	// Network and Lessons are read once, at the start: where the phone is and what has worked in which network.
	Network string                       `json:"network,omitempty"`
	Lessons map[string]map[string]Lesson `json:"lessons,omitempty"`
}

type DNSConfig struct {
	Address string `json:"address"` // ip
	Name    string `json:"name"`    // name on the certificate; empty means plain DNS
}

const (
	RoomDirect = "direct"
	RoomVPN    = "vpn"
	RoomChain  = "chain"
	RoomBlock  = "block"
)

type Room struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Servers the room may use, any if empty.
	Servers []string `json:"servers,omitempty"`
	// Entry and Exit are the two servers of a chain.
	Entry string `json:"entry,omitempty"`
	Exit  string `json:"exit,omitempty"`
	// Noise hides the sizes and times of what goes through the room.
	Noise bool `json:"noise,omitempty"`
}

type Server struct {
	ID    string     `json:"id"`
	Name  string     `json:"name"`
	Links []LinkConf `json:"links"`
	// Source is the subscription that the server came from.
	Source string `json:"source,omitempty"`
	// Token opens the sessions of a server that is reached without AmneziaWG.
	Token string `json:"token,omitempty"`
}

// LinkConf is one way to reach a server.
type LinkConf struct {
	Kind string          `json:"kind"` // awg | xray | call | bridge
	Name string          `json:"name"`
	AWG  *AWGConf        `json:"awg,omitempty"`
	Xray json.RawMessage `json:"xray,omitempty"`
}

type AWGConf struct {
	PrivateKey string            `json:"privateKey"`
	Addresses  []string          `json:"addresses"`
	MTU        int               `json:"mtu,omitempty"`
	PublicKey  string            `json:"publicKey"`
	Preshared  string            `json:"preshared,omitempty"`
	Endpoint   string            `json:"endpoint"`
	Keepalive  int               `json:"keepalive,omitempty"`
	Params     map[string]string `json:"params,omitempty"` // jc, s1, h1 ... in the names of the UAPI
}

func (c *Config) server(id string) *Server {
	for i := range c.Servers {
		if c.Servers[i].ID == id {
			return &c.Servers[i]
		}
	}
	return nil
}
