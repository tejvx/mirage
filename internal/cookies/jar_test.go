package cookies_test

import (
	"net/url"
	"testing"
	"time"

	"mirage/internal/cookies"
)

func mustURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil {
		panic(err)
	}
	return u
}

func TestRFC6265PrefixesPublicSuffixAndSameSite(t *testing.T) {
	jar := cookies.NewJar()
	now := time.Now()

	// Public suffix attack rejected
	jar.SetFromHeader(mustURL("https://evil.co.uk/login"), "evil=1; Domain=co.uk; Path=/", now)
	if got := jar.HeaderValue(mustURL("https://victim.co.uk/"), cookies.RequestContext{IsTopLevelNav: true, Method: "GET"}, now); got != "" {
		t.Fatalf("supercookie on public suffix should be rejected, got %q", got)
	}

	// __Host- rejects Domain attribute, non-root Path, or insecure origin
	jar.SetFromHeader(mustURL("https://app.example.com/"), "__Host-bad=1; Domain=app.example.com; Secure; Path=/", now)
	jar.SetFromHeader(mustURL("https://app.example.com/sub/"), "__Host-badpath=1; Secure; Path=/sub", now)
	jar.SetFromHeader(mustURL("http://app.example.com/"), "__Host-http=1; Secure; Path=/", now)
	jar.SetFromHeader(mustURL("https://app.example.com/"), "__Host-good=ok; Secure; Path=/; HttpOnly; SameSite=Lax", now)

	// Verify only __Host-good persisted
	gotSame := jar.HeaderValue(mustURL("https://app.example.com/dash"), cookies.RequestContext{IsTopLevelNav: true, Method: "GET", SiteOrigin: mustURL("https://app.example.com/")}, now)
	if gotSame != "__Host-good=ok" {
		t.Fatalf("expected only __Host-good=ok, got %q", gotSame)
	}

	// SameSite rules on cross-site vs top-level navigation vs XHR
	jar.SetFromHeader(mustURL("https://shop.example.org/"), "sid=strict; Secure; SameSite=Strict; Path=/", now)
	jar.SetFromHeader(mustURL("https://shop.example.org/"), "lax=1; Secure; SameSite=Lax; Path=/", now)
	jar.SetFromHeader(mustURL("https://shop.example.org/"), "cross=yes; Secure; SameSite=None; Path=/", now)

	crossOrigin := mustURL("https://referrer.other.net/")
	topNav := jar.HeaderValue(mustURL("https://shop.example.org/item"), cookies.RequestContext{IsTopLevelNav: true, Method: "GET", SiteOrigin: crossOrigin}, now)
	if topNav != "lax=1; cross=yes" && topNav != "cross=yes; lax=1" {
		t.Fatalf("cross-site top-level GET should include Lax+None, exclude Strict; got %q", topNav)
	}

	crossFetch := jar.HeaderValue(mustURL("https://shop.example.org/api"), cookies.RequestContext{IsTopLevelNav: false, Method: "GET", SiteOrigin: crossOrigin}, now)
	if crossFetch != "cross=yes" {
		t.Fatalf("cross-site subresource/fetch should include only SameSite=None; got %q", crossFetch)
	}

	// Snapshot Export/Restore + Max-Age deletion
	snap := jar.Export(now)
	restored := cookies.NewJar()
	restored.Restore(snap, now)
	restored.SetFromHeader(mustURL("https://shop.example.org/"), "lax=; Max-Age=0; Path=/; Secure", now)
	if v := restored.HeaderValue(mustURL("https://shop.example.org/api"), cookies.RequestContext{IsTopLevelNav: true, Method: "GET", SiteOrigin: crossOrigin}, now); v != "cross=yes" {
		t.Fatalf("expected lax deleted via Max-Age=0, leaving only cross=yes; got %q", v)
	}
}
