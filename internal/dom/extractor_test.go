package dom_test

import (
	"net/url"
	"strings"
	"testing"

	"mirage/internal/dom"
)

func TestDOMExtractHydrationSanitizeMarkdownAndSelectors(t *testing.T) {
	base, _ := url.Parse("https://shop.example.com/catalog/item")
	rawHTML := `<!doctype html>
<html>
<head>
  <title>Demo Store — Widget</title>
  <base href="https://shop.example.com/v2/">
  <meta name="description" content="Fast widget catalog">
  <meta name="referrer" content="origin">
  <meta property="og:title" content="OG Widget">
  <meta http-equiv="refresh" content="0; url=next-step">
  <link rel="canonical" href="https://shop.example.com/catalog/item">
  <link rel="stylesheet" href="assets/app.css">
  <script type="application/ld+json">{"@type":"Product","name":"HyperWidget","price":"19.99"}</script>
  <script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"sku":"W-42"}}}</script>
  <script>alert("xss")</script>
</head>
<body onload="steal()">
  <nav><a href="/home">Home</a></nav>
  <main>
    <h1>Hyper Widget</h1>
    <p class="price">$19.99</p>
    <p>Visit <a href="details?id=1" onclick="evil()">Details</a></p>
    <form id="buy" action="checkout" method="post">
      <input type="hidden" name="csrf" value="secret_csrf_1">
      <input type="text" name="qty" value="1">
      <select name="color"><option value="blue">Blue</option><option value="red" selected>Red</option></select>
      <button type="submit">Buy</button>
    </form>
  </main>
  <footer><img src="img/badge.png" onerror="pwn()"></footer>
</body>
</html>`

	doc := dom.Inspect(base, []byte(rawHTML))

	if doc.Title != "Demo Store — Widget" {
		t.Fatalf("unexpected title: %q", doc.Title)
	}
	if doc.MetaReferrer != "origin" {
		t.Fatalf("expected meta referrer 'origin', got %q", doc.MetaReferrer)
	}
	if doc.MetaRefreshURL != "https://shop.example.com/v2/next-step" {
		t.Fatalf("expected resolved base meta refresh, got %q", doc.MetaRefreshURL)
	}
	if len(doc.Forms) != 1 {
		t.Fatalf("expected 1 form, got %d", len(doc.Forms))
	}
	f := doc.Forms[0]
	if f.Action != "https://shop.example.com/v2/checkout" || f.Method != "POST" {
		t.Fatalf("unexpected resolved form action/method: %s %s", f.Method, f.Action)
	}
	if len(f.Fields) < 3 || f.Fields[0].Value != "secret_csrf_1" || f.Fields[2].Value != "red" {
		t.Fatalf("unexpected form fields parsed: %+v", f.Fields)
	}
	if len(doc.JSONLD) != 1 || doc.NextData == "" {
		t.Fatalf("expected JSON-LD & __NEXT_DATA__ extraction, got jsonld=%d next=%q", len(doc.JSONLD), doc.NextData)
	}

	sel := dom.QuerySelector([]byte(rawHTML), base, "main h1, main .price")
	if len(sel) != 2 || sel[0].Text != "Hyper Widget" || sel[1].Text != "$19.99" {
		t.Fatalf("unexpected CSS selector results: %+v", sel)
	}

	if !strings.Contains(doc.Markdown, "# Hyper Widget") || !strings.Contains(doc.Markdown, "[Details](https://shop.example.com/v2/details?id=1)") {
		t.Fatalf("expected structured markdown headings & resolved links, got:\n%s", doc.Markdown)
	}

	if strings.Contains(strings.ToLower(doc.SanitizedHTML), "<script") ||
		strings.Contains(strings.ToLower(doc.SanitizedHTML), "onload=") ||
		strings.Contains(strings.ToLower(doc.SanitizedHTML), "onclick=") ||
		strings.Contains(strings.ToLower(doc.SanitizedHTML), "onerror=") {
		t.Fatalf("sanitized preview leaked executable script/handler:\n%s", doc.SanitizedHTML)
	}
}

func TestWAFSignalDetection(t *testing.T) {
	sig := dom.DetectSignals(403, map[string]string{"cf-mitigated": "challenge", "server": "cloudflare"}, []byte("<title>Just a moment...</title><div class=\"cf-turnstile\"></div>"))
	if !sig.ChallengeDetected || sig.Provider != "Cloudflare" {
		t.Fatalf("expected Cloudflare challenge detection, got %+v", sig)
	}
}
