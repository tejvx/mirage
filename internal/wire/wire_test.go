package wire_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"

	"mirage/internal/profiles"
	"mirage/internal/wire"
)

func mustURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil {
		panic(err)
	}
	return u
}

func TestSSRFIPValidation(t *testing.T) {
	blocked := []string{
		"127.0.0.1",
		"::1",
		"::ffff:127.0.0.1",
		"10.0.0.5",
		"172.16.4.2",
		"192.168.1.10",
		"169.254.169.254",
		"100.64.0.1",
		"0.0.0.0",
		"fe80::1",
		"fc00::1",
	}
	for _, raw := range blocked {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("failed parse %s", raw)
		}
		if err := wire.CheckPublicIP(ip); err == nil {
			t.Fatalf("expected private/reserved IP %s to be blocked in public mode", raw)
		}
	}

	allowed := []string{"1.1.1.1", "8.8.8.8", "93.184.216.34", "2606:4700:4700::1111"}
	for _, raw := range allowed {
		ip := net.ParseIP(raw)
		if err := wire.CheckPublicIP(ip); err != nil {
			t.Fatalf("expected public IP %s allowed, got err %v", raw, err)
		}
	}
}

func TestContextAwareHeadersAndOrder(t *testing.T) {
	chrome, _ := profiles.Resolve("chrome_155_win")
	target := mustURL("https://api.example.com/v1/items")
	sameSiteCur := mustURL("https://app.example.com/dashboard?token=secret")

	hdrs, order := wire.BuildHeaders(chrome, wire.HeaderSpec{
		Method:         "POST",
		TargetURL:      target,
		InitiatorURL:   sameSiteCur,
		Role:           wire.RoleFetch,
		ReferrerPolicy: "strict-origin-when-cross-origin",
		ContentType:    "application/json",
		ContentLength:  14,
	})

	if got := hdrs.Get("Sec-Fetch-Site"); got != "same-site" {
		t.Fatalf("expected same-site, got %q", got)
	}
	if got := hdrs.Get("Sec-Fetch-Mode"); got != "cors" {
		t.Fatalf("expected cors, got %q", got)
	}
	if got := hdrs.Get("Sec-Fetch-Dest"); got != "empty" {
		t.Fatalf("expected empty, got %q", got)
	}
	if got := hdrs.Get("Origin"); got != "https://app.example.com" {
		t.Fatalf("expected Origin https://app.example.com, got %q", got)
	}
	// Referrer-Policy strict-origin-when-cross-origin across subdomains strips path & query cleanly to origin/
	if got := hdrs.Get("Referer"); got != "https://app.example.com/" {
		t.Fatalf("expected stripped cross-origin referer https://app.example.com/, got %q", got)
	}
	if hdrs.Get("Upgrade-Insecure-Requests") != "" {
		t.Fatalf("fetch role must not emit upgrade-insecure-requests")
	}
	if len(order) < 8 || order[0] != "content-length" {
		t.Fatalf("expected deterministic header order starting with content-length, got %v", order)
	}

	ff, _ := profiles.Resolve("firefox_148_win")
	ffHdrs, _ := wire.BuildHeaders(ff, wire.HeaderSpec{
		Method:    "GET",
		TargetURL: target,
		Role:      wire.RoleNavigate,
	})
	if ffHdrs.Get("Sec-Ch-Ua") != "" {
		t.Fatalf("Firefox must omit Sec-CH-UA")
	}
	if ffHdrs.Get("Te") != "trailers" {
		t.Fatalf("Firefox navigate should set te: trailers, got %q", ffHdrs.Get("Te"))
	}
}

func TestTransportDecompressionBrotliZstdGzipAndSSRFBlock(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/br":
			var buf bytes.Buffer
			bw := brotli.NewWriter(&buf)
			_, _ = bw.Write([]byte("hello-brotli"))
			_ = bw.Close()
			w.Header().Set("Content-Encoding", "br")
			_, _ = w.Write(buf.Bytes())
		case "/zstd":
			var buf bytes.Buffer
			zw, _ := zstd.NewWriter(&buf)
			_, _ = zw.Write([]byte("hello-zstd"))
			_ = zw.Close()
			w.Header().Set("Content-Encoding", "zstd")
			_, _ = w.Write(buf.Bytes())
		case "/gzip":
			var buf bytes.Buffer
			gw := gzip.NewWriter(&buf)
			_, _ = gw.Write([]byte("hello-gzip"))
			_ = gw.Close()
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = w.Write(buf.Bytes())
		default:
			fmt.Fprint(w, r.Header.Get("User-Agent"))
		}
	}))
	defer ts.Close()

	prof, _ := profiles.Resolve("chrome_155_win")

	// Public mode MUST block localhost httptest server!
	pubTransport := wire.NewTransport(wire.Options{RestrictPrivateNet: true})
	_, err := pubTransport.Execute(context.Background(), prof, wire.RequestSpec{
		Method:    "GET",
		TargetURL: mustURL(ts.URL + "/gzip"),
		Role:      wire.RoleNavigate,
	})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "blocked") {
		t.Fatalf("expected public SSRF guard to block localhost server, got %v", err)
	}

	// Personal mode allows localhost & transparently decodes br/zstd/gzip
	privTransport := wire.NewTransport(wire.Options{RestrictPrivateNet: false})
	for path, expect := range map[string]string{
		"/br":   "hello-brotli",
		"/zstd": "hello-zstd",
		"/gzip": "hello-gzip",
	} {
		res, err := privTransport.Execute(context.Background(), prof, wire.RequestSpec{
			Method:    "GET",
			TargetURL: mustURL(ts.URL + path),
			Role:      wire.RoleNavigate,
		})
		if err != nil {
			t.Fatalf("%s failed: %v", path, err)
		}
		if string(res.Body) != expect {
			t.Fatalf("%s expected %q, got %q", path, expect, string(res.Body))
		}
		if res.Timings.TotalMS < 0 {
			t.Fatalf("expected non-negative timing")
		}
	}
}
