package core

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// SSH is the way to a server of one's own.
type SSH struct {
	Address  string `json:"address"` // host or host:port
	User     string `json:"user"`
	Password string `json:"password,omitempty"`
	Key      string `json:"key,omitempty"`
	// Fingerprint of the host key that the user has agreed to
	Fingerprint string `json:"fingerprint"`
	// Options for the installer
	Name        string `json:"name,omitempty"`
	RealityPort int    `json:"realityPort,omitempty"`
	Target      string `json:"target,omitempty"`
	ServerName  string `json:"serverName,omitempty"`
}

func (s *SSH) hostPort() string {
	a := strings.TrimSpace(s.Address)
	if _, _, err := net.SplitHostPort(a); err == nil {
		return a
	}
	return net.JoinHostPort(strings.Trim(a, "[]"), "22")
}

var errSeen = errors.New("seen")

// Fingerprint asks the server who it is, without logging in.
func Fingerprint(s *SSH) (string, error) {
	var got string
	c := &ssh.ClientConfig{User: "root", Timeout: 10 * time.Second, HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
		got = ssh.FingerprintSHA256(k)
		return errSeen
	}}
	l, err := ssh.Dial("tcp", s.hostPort(), c)
	if err == nil {
		l.Close()
	}
	if got == "" {
		return "", errors.New("сервер не отвечает по SSH")
	}
	return got, nil
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Provision installs the server program and returns the way to connect. program gives it for amd64 or arm64, gzipped.
func Provision(s *SSH, program func(arch string) []byte, step func(string)) ([]Server, error) {
	if s.Fingerprint == "" {
		return nil, errors.New("отпечаток сервера не подтверждён")
	}
	var auth []ssh.AuthMethod
	if s.Key != "" {
		var k ssh.Signer
		var err error
		if s.Password != "" {
			k, err = ssh.ParsePrivateKeyWithPassphrase([]byte(s.Key), []byte(s.Password))
		}
		if s.Password == "" || err != nil {
			k, err = ssh.ParsePrivateKey([]byte(s.Key))
		}
		if err != nil {
			return nil, errors.New("не удалось прочитать ключ SSH")
		}
		auth = append(auth, ssh.PublicKeys(k))
	} else {
		auth = append(auth, ssh.Password(s.Password))
	}
	step("Подключаюсь")
	c, err := ssh.Dial("tcp", s.hostPort(), &ssh.ClientConfig{User: or(s.User, "root"), Auth: auth, Timeout: 15 * time.Second,
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			if ssh.FingerprintSHA256(k) != s.Fingerprint {
				return errors.New("отпечаток сервера изменился")
			}
			return nil
		}})
	if err != nil {
		if strings.Contains(err.Error(), "отпечаток") {
			return nil, errors.New("отпечаток сервера изменился, установка остановлена")
		}
		if strings.Contains(err.Error(), "unable to authenticate") {
			return nil, errors.New("сервер не принял логин, пароль или ключ")
		}
		return nil, errors.New("не удалось подключиться к серверу")
	}
	defer c.Close()
	run := func(cmd string, in io.Reader) (string, error) {
		n, err := c.NewSession()
		if err != nil {
			return "", err
		}
		defer n.Close()
		var out, bad bytes.Buffer
		n.Stdin, n.Stdout, n.Stderr = in, &out, &bad
		t := time.AfterFunc(3*time.Minute, func() { c.Close() })
		defer t.Stop()
		if err := n.Run(cmd); err != nil {
			return "", fmt.Errorf("%s", or(strings.TrimSpace(bad.String()), err.Error()))
		}
		return strings.TrimSpace(out.String()), nil
	}
	info, err := run("uname -sm; id -u", nil)
	if err != nil {
		return nil, err
	}
	arch := ""
	switch {
	case strings.Contains(info, "Linux x86_64"):
		arch = "amd64"
	case strings.Contains(info, "Linux aarch64"):
		arch = "arm64"
	default:
		return nil, errors.New("нужен Linux на x86-64 или ARM64")
	}
	sudo := ""
	if !strings.HasSuffix(info, "\n0") {
		sudo = "sudo -n "
	}
	step("Передаю программу")
	packed, err := gzip.NewReader(bytes.NewReader(program(arch)))
	if err != nil {
		return nil, errors.New("в приложении нет программы для этого сервера")
	}
	tmp, err := run("mktemp -d", nil)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(tmp, "/") {
		return nil, errors.New("сервер ответил неожиданно")
	}
	defer func() { _, _ = run("rm -rf -- "+quote(tmp), nil) }()
	exe := quote(tmp + "/yoloserver")
	if _, err := run("cat > "+exe+" && chmod 700 "+exe, packed); err != nil {
		return nil, err
	}
	step("Настраиваю")
	host, _, _ := net.SplitHostPort(s.hostPort())
	cmd := sudo + exe + " install -host " + quote(host)
	if s.Name != "" {
		cmd += " -name " + quote(s.Name)
	}
	if s.RealityPort != 0 {
		cmd += fmt.Sprintf(" -reality-port %d", s.RealityPort)
	}
	if s.Target != "" {
		cmd += " -target " + quote(s.Target)
	}
	if s.ServerName != "" {
		cmd += " -sni " + quote(s.ServerName)
	}
	out, err := run(cmd, nil)
	if err != nil {
		return nil, err
	}
	step("Готово")
	return Import(out)
}
