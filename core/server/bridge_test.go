package server

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	xnet "github.com/xtls/xray-core/common/net"
	xcore "github.com/xtls/xray-core/core"
)

// bucket is a storage with the few things of S3 that the way needs.
type bucket struct {
	mu    sync.Mutex
	files map[string][]byte
}

func (b *bucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/box"), "/")
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case r.Method == "GET" && name == "":
		type item struct {
			Key          string
			Size         int
			LastModified string
			ETag         string
		}
		out := struct {
			XMLName     xml.Name `xml:"ListBucketResult"`
			IsTruncated bool
			Contents    []item
		}{}
		q := r.URL.Query()
		for k, v := range b.files {
			if strings.HasPrefix(k, q.Get("prefix")) && k > q.Get("start-after") {
				out.Contents = append(out.Contents, item{k, len(v), time.Now().UTC().Format(time.RFC3339), `"x"`})
			}
		}
		sort.Slice(out.Contents, func(i, j int) bool { return out.Contents[i].Key < out.Contents[j].Key })
		w.Header().Set("Content-Type", "application/xml")
		_ = xml.NewEncoder(w).Encode(out)
	case r.Method == "GET" || r.Method == "HEAD":
		v, ok := b.files[name]
		if !ok {
			w.WriteHeader(404)
			fmt.Fprint(w, "<Error><Code>NoSuchKey</Code></Error>")
			return
		}
		w.Header().Set("ETag", `"x"`)
		_, _ = w.Write(v)
	case r.Method == "PUT":
		b.files[name], _ = io.ReadAll(r.Body)
		w.Header().Set("ETag", `"x"`)
	case r.Method == "DELETE":
		delete(b.files, name)
		w.WriteHeader(204)
	default:
		w.WriteHeader(405)
	}
}

func through(t *testing.T, b *Bridge, patch func(map[string]any)) {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
	in, err := b.start("127.0.0.1", []string{"10.0.0.0/8"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	var o map[string]any
	_ = json.Unmarshal(b.Link("127.0.0.1", b.UUID).Xray, &o)
	patch(o)
	j, _ := json.Marshal(map[string]any{"log": map[string]any{"loglevel": "none"}, "outbounds": []any{o}})
	x, err := startXray(j)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	at := netip.MustParseAddrPort(l.Addr().String())
	c, err := xcore.Dial(context.Background(), x, xnet.TCPDestination(xnet.IPAddress(at.Addr().AsSlice()), xnet.Port(at.Port())))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	stop := time.AfterFunc(25*time.Second, func() { c.Close() })
	defer stop.Stop()
	text := strings.Repeat("yolo", 10000)
	go func() { _, _ = io.WriteString(c, text) }()
	got := make([]byte, len(text))
	if _, err := io.ReadFull(c, got); err != nil || string(got) != text {
		t.Fatal("nothing came back:", err)
	}
}

func TestBridgeStorage(t *testing.T) {
	s := httptest.NewServer(&bucket{files: map[string][]byte{}})
	defer s.Close()
	b, _ := newBridge("s3")
	b.Endpoint, b.Region, b.Bucket, b.Access, b.Secret, b.Folder = s.URL, "ru-msk", "box", "a", "b", "f"
	through(t, b, func(map[string]any) {})
}

func TestBridgeCDN(t *testing.T) {
	for _, get := range []bool{false, true} {
		b, _ := newBridge("cdn")
		l, _ := net.Listen("tcp4", "127.0.0.1:0")
		b.Port = l.Addr().(*net.TCPAddr).Port
		l.Close()
		b.Host, b.Path, b.Get = "cdn.example", "/abc/", get
		through(t, b, func(o map[string]any) {
			// without the CDN there is nobody to do TLS
			set := o["settings"].(map[string]any)
			set["address"], set["port"] = "127.0.0.1", b.Port
			st := o["streamSettings"].(map[string]any)
			delete(st, "security")
			delete(st, "tlsSettings")
		})
	}
}

func TestBridgeAddress(t *testing.T) {
	for a, want := range map[string][3]string{
		"https://my.hb.ru-msk.vkcloud-storage.ru":  {"https://hb.ru-msk.vkcloud-storage.ru", "my", "ru-msk"},
		"hb.ru-msk.vkcloud-storage.ru/my":          {"https://hb.ru-msk.vkcloud-storage.ru", "my", "ru-msk"},
		"https://storage.yandexcloud.net/my/":      {"https://storage.yandexcloud.net", "my", "ru-central1"},
		"https://s3.ru-1.storage.selcloud.ru/my":   {"https://s3.ru-1.storage.selcloud.ru", "my", "ru-1"},
		"https://my.s3.eu-central-1.amazonaws.com": {"https://s3.eu-central-1.amazonaws.com", "my", "eu-central-1"},
	} {
		b := &Bridge{}
		if err := b.store(a, "x", "y"); err != nil || [3]string{b.Endpoint, b.Bucket, b.Region} != want {
			t.Error(a, err, b.Endpoint, b.Bucket, b.Region)
		}
	}
}
