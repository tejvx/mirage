# Mirage

Protocol-accurate zero-browser HTTP/TLS/HTTP-2 emulator and interactive virtual browser hub built in pure Go (`CGO_ENABLED=0`) with an embedded web studio.

Mirage replicates real Chrome, Firefox, Edge, and Safari wire fingerprints, ordered HTTP/2 frames, context-aware browser headers, RFC 6265 cookies, HTML forms, and SPA hydration payloads over direct HTTP requests — without launching Chromium or any headless browser process.

## Highlights

- **Exact Wire Fingerprints**: Pure-Go `uTLS` + custom `HTTP/2` `SETTINGS`, `WINDOW_UPDATE`, priority flags, GREASE, post-quantum `X25519MLKEM768`, ALPS, ECH, and exact pseudo-header ordering (`:method,:authority,:scheme,:path`, Firefox `m,p,a,s`, Safari `m,s,p,a`).
- **Context-Aware Header Engine**: Automatically synthesizes `Sec-CH-UA*`, dynamic `Sec-Fetch-Site` (`none` / `same-origin` / `same-site` / `cross-site`), `Sec-Fetch-Mode`, `Referer` (respecting `Referrer-Policy`), `Origin`, and exact header order per request role (`navigate`, `fetch`, `form`, `subresource`).
- **Real Stateful Virtual Browser Tabs**: Persistent PublicSuffix-aware RFC 6265 Cookie Jar (`__Host-`, `__Secure-`, `SameSite`, `HttpOnly`, `Secure`), redirect chain resolution (`301`/`302`/`303`/`307`/`308` + `<meta http-equiv="refresh">`), history navigation (`Back` / `Forward` / `Reload`), portable session JSON save/restore, and full HAR 1.2 export.
- **Zero-JS DOM & Hydration Extraction**: Parses HTML5 trees, resolves `<base href>`, extracts `<form>` inputs + hidden CSRF tokens automatically, executes CSS selector queries, extracts JSON-LD, OpenGraph, `#__NEXT_DATA__`, Next.js App Router `__next_f` payloads, Nuxt/Remix state, discovered API endpoints, Clean Markdown, and sanitized static previews.
- **Dual Mode (Public + Personal)**:
  - **Personal Mode**: Full local CLI (`fetch`, `browse` REPL, `diff`, `check`, `serve`), Go SDK (`pkg/mirage`), HTTP/HTTPS/SOCKS5 proxies, local dev target access.
  - **Public Mode (`--public` / `PUBLIC_MODE=true`)**: Strict post-DNS socket `Control` SSRF blocker, private network isolation, bounded payloads, rate limiting, and session TTL eviction.

## Quick Start (Personal CLI)

```powershell
# Build single self-contained binary (~20 MB RAM, zero external deps)
cd web && pnpm install && pnpm run build && cd ..
$env:CGO_ENABLED = "0"
go build -ldflags="-s -w" -o mirage.exe ./cmd/mirage

# Single fetch with Chrome 155 TLS + H2 parity as Clean Markdown
mirage fetch https://example.com --persona chrome_155_win --markdown

# Interactive terminal virtual browser (forms, links, cookies, back/forward, HAR)
mirage browse https://news.ycombinator.com

# Compare one URL concurrently across Chrome, Firefox, Safari, and Android
mirage diff https://tls.peet.ws/api/all

# Verify live TLS JA4 & Akamai HTTP/2 fingerprint
mirage check --persona chrome_155_win

# Launch embedded Virtual Browser Studio locally
mirage serve --port 8080
```

## Public API Quick Reference

- `GET /healthz` — Service status & active mode
- `GET /api/v1/profiles` — Supported browser personas & HTTP/2 signatures
- `POST /api/v1/fetch` — Stateless 1-call browser fetch + CSS selectors + HAR
- `POST /api/v1/diff` — Concurrent multi-browser comparison across personas
- `POST /api/v1/tabs` — Create stateful virtual browser tab
- `POST /api/v1/tabs/{id}/navigate` — Navigate with cookies, redirects, DOM extraction
- `POST /api/v1/tabs/{id}/form` — Submit parsed HTML form preserving hidden/CSRF fields
- `POST /api/v1/tabs/{id}/click` — Follow extracted link inside active tab
- `POST /api/v1/tabs/{id}/selector` — Run CSS selector query on active DOM
- `GET /api/v1/tabs/{id}/har` — Export complete HAR 1.2 trace
- `POST /api/v1/parity` — Live TLS + HTTP/2 wire parity check

## Go SDK (`pkg/mirage`)

```go
package main

import (
	"context"
	"fmt"
	"mirage/pkg/mirage"
)

func main() {
	client := mirage.New()
	tab, _ := client.NewTab("chrome_155_win")
	snap, _ := tab.Navigate(context.Background(), "https://example.com", mirage.NavigateOptions{})
	fmt.Println(snap.StatusCode, snap.DOM.Title, snap.AkamaiH2)
}
```
