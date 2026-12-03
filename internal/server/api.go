package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirage/internal/dom"
	"mirage/internal/engine"
	"mirage/internal/profiles"
	"mirage/internal/ui"
)

type Config struct {
	PublicMode   bool
	ParityURL    string
	RateLimitMin int
	MaxTabs      int
	MaxBodyBytes int64
	StaticFS     fs.FS
}

type ipBucket struct {
	tokens    float64
	lastCheck time.Time
}

type rateLimiter struct {
	mu      sync.Mutex
	perMin  float64
	buckets map[string]*ipBucket
}

func newRateLimiter(perMin int) *rateLimiter {
	if perMin <= 0 {
		perMin = 60
	}
	return &rateLimiter{
		perMin:  float64(perMin),
		buckets: make(map[string]*ipBucket),
	}
}

func (rl *rateLimiter) allow(ip string) (bool, int) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := time.Now()
	if len(rl.buckets) > 4096 {
		for k, b := range rl.buckets {
			if now.Sub(b.lastCheck) > 10*time.Minute {
				delete(rl.buckets, k)
			}
		}
	}
	b, ok := rl.buckets[ip]
	if !ok {
		b = &ipBucket{tokens: rl.perMin, lastCheck: now}
		rl.buckets[ip] = b
	}
	elapsedMin := now.Sub(b.lastCheck).Seconds() / 60.0
	b.tokens += elapsedMin * rl.perMin
	if b.tokens > rl.perMin {
		b.tokens = rl.perMin
	}
	b.lastCheck = now
	if b.tokens < 1.0 {
		waitSec := int((1.0-b.tokens)/(rl.perMin/60.0)) + 1
		return false, waitSec
	}
	b.tokens -= 1.0
	return true, 0
}

func extractClientIP(r *http.Request) string {
	if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" {
		if net.ParseIP(cf) != nil {
			return cf
		}
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		parts := strings.Split(xff, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			cand := strings.TrimSpace(parts[i])
			if net.ParseIP(cand) != nil {
				return cand
			}
		}
	}
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && h != "" {
		return h
	}
	return r.RemoteAddr
}

func NewHandler(cfg Config) http.Handler {
	startedAt := time.Now()
	maxBody := cfg.MaxBodyBytes
	if maxBody <= 0 {
		if cfg.PublicMode {
			maxBody = 4 * 1024 * 1024
		} else {
			maxBody = 32 * 1024 * 1024
		}
	}
	mgr := engine.NewManager(engine.ManagerConfig{
		RestrictPrivateNet: cfg.PublicMode,
		MaxTabs:            cfg.MaxTabs,
		IdleTTL:            30 * time.Minute,
		MaxBodyBytes:       maxBody,
	})
	staticFS := cfg.StaticFS
	if staticFS == nil {
		staticFS = ui.DistFS()
	}
	parityURL := cfg.ParityURL
	if parityURL == "" {
		parityURL = "https://tls.peet.ws/api/all"
	}
	rl := newRateLimiter(cfg.RateLimitMin)

	go func() {
		tk := time.NewTicker(5 * time.Minute)
		defer tk.Stop()
		for range tk.C {
			mgr.CleanupIdle()
		}
	}()

	writeJSON := func(w http.ResponseWriter, status int, payload any) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(payload)
	}

	writeErr := func(w http.ResponseWriter, status int, msg string) {
		writeJSON(w, status, map[string]any{"ok": false, "error": msg})
	}

	readJSON := func(r *http.Request, dst any) error {
		limited := io.LimitReader(r.Body, 512*1024+1)
		b, err := io.ReadAll(limited)
		if err != nil {
			return err
		}
		if len(b) > 512*1024 {
			return fmt.Errorf("request JSON payload too large")
		}
		if len(bytes.TrimSpace(b)) == 0 {
			return nil
		}
		return json.Unmarshal(b, dst)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")

		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}

		p := r.URL.Path

		if p == "/healthz" && r.Method == http.MethodGet {
			mode := "personal"
			if cfg.PublicMode {
				mode = "public"
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":         true,
				"service":    "mirage",
				"mode":       mode,
				"profiles":   len(profiles.List()),
				"uptime_sec": int64(time.Since(startedAt).Seconds()),
			})
			return
		}

		if p == "/api/v1/profiles" && r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":       true,
				"profiles": profiles.Summaries(),
			})
			return
		}

		if p == "/api/v1/echo" {
			body, _ := io.ReadAll(io.LimitReader(r.Body, 64*1024))
			hdrList := make([][]string, 0, len(r.Header))
			for k, vals := range r.Header {
				for _, v := range vals {
					hdrList = append(hdrList, []string{k, v})
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":        true,
				"method":    r.Method,
				"proto":     r.Proto,
				"host":      r.Host,
				"path":      r.URL.RequestURI(),
				"remote_ip": extractClientIP(r),
				"headers":   hdrList,
				"body_len":  len(body),
				"body":      string(body),
			})
			return
		}

		// Rate limit expensive network/session mutation calls in Public Mode
		if cfg.PublicMode && strings.HasPrefix(p, "/api/v1/") && r.Method != http.MethodGet {
			if ok, retry := rl.allow(extractClientIP(r)); !ok {
				w.Header().Set("Retry-After", strconv.Itoa(retry))
				writeErr(w, http.StatusTooManyRequests, "rate limit exceeded; slow down requests")
				return
			}
		}

		if p == "/api/v1/fetch" && r.Method == http.MethodPost {
			var body struct {
				URL               string            `json:"url"`
				Persona           string            `json:"persona"`
				Method            string            `json:"method"`
				Headers           map[string]string `json:"headers"`
				ContentType       string            `json:"content_type"`
				Body              string            `json:"body"`
				FollowRedirects   *bool             `json:"follow_redirects"`
				FollowMetaRefresh bool              `json:"follow_meta_refresh"`
				PrewarmAssets     bool              `json:"prewarm_assets"`
				Selectors         []string          `json:"selectors"`
				ForceHTTP1        bool              `json:"force_http1"`
				Proxy             string            `json:"proxy"`
			}
			if err := readJSON(r, &body); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			tab, err := mgr.CreateTab(body.Persona, body.Proxy)
			if err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			defer mgr.DeleteTab(tab.ID)

			maxRedir := 10
			if body.FollowRedirects != nil && !*body.FollowRedirects {
				maxRedir = 0
			}
			var snap *engine.TabSnapshot
			method := strings.ToUpper(strings.TrimSpace(body.Method))
			if method == "" || method == "GET" {
				snap, err = tab.Navigate(r.Context(), body.URL, engine.NavigateOptions{
					MaxRedirects:      maxRedir,
					FollowMetaRefresh: body.FollowMetaRefresh,
					PrewarmAssets:     body.PrewarmAssets,
					ExtraHeaders:      body.Headers,
					ForceHTTP1:        body.ForceHTTP1,
				})
			} else {
				snap, err = tab.Navigate(r.Context(), body.URL, engine.NavigateOptions{
					MaxRedirects:   maxRedir,
					ExtraHeaders:   body.Headers,
					MethodOverride: method,
					ContentType:    body.ContentType,
					Body:           []byte(body.Body),
					ForceHTTP1:     body.ForceHTTP1,
				})
			}
			if err != nil {
				writeErr(w, mapFetchErrorStatus(err), err.Error())
				return
			}
			selOut := make(map[string][]dom.SelectorMatch)
			for _, sel := range body.Selectors {
				if strings.TrimSpace(sel) != "" {
					selOut[sel] = tab.QuerySelector(sel)
				}
			}
			resMap := map[string]any{
				"ok":                true,
				"persona_id":        snap.PersonaID,
				"persona_name":      snap.PersonaName,
				"akamai_h2":         snap.AkamaiH2,
				"expected_ja4":      snap.JA4Prefix,
				"final_url":         snap.FinalURL,
				"status_code":       snap.StatusCode,
				"status":            snap.Status,
				"proto":             snap.Proto,
				"remote_ip":         snap.RemoteIP,
				"tls_cipher":        snap.TLSCipher,
				"tls_version":       snap.TLSVersion,
				"timings":           snap.Timings,
				"sent_pseudo_order": snap.SentPseudoOrder,
				"sent_headers":      snap.SentHeaders,
				"response_headers":  snap.ResponseHeaders,
				"redirect_hops":     snap.RedirectHops,
				"signals":           snap.Signals,
				"dom":               snap.DOM,
				"body_text":         snap.BodyText,
				"cookies":           snap.Cookies,
				"curl_snippet":      snap.CurlSnippet,
				"har":               tab.ExportHAR(),
			}
			if len(selOut) > 0 {
				resMap["selector_results"] = selOut
			}
			writeJSON(w, http.StatusOK, resMap)
			return
		}

		if p == "/api/v1/diff" && r.Method == http.MethodPost {
			var body struct {
				URL      string   `json:"url"`
				Personas []string `json:"personas"`
			}
			if err := readJSON(r, &body); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			if _, err := url.ParseRequestURI(strings.TrimSpace(body.URL)); err != nil {
				writeErr(w, http.StatusBadRequest, "valid absolute url required")
				return
			}
			rows := mgr.DiffPersonas(r.Context(), body.URL, body.Personas)
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":      true,
				"url":     body.URL,
				"results": rows,
			})
			return
		}

		if p == "/api/v1/parity" && r.Method == http.MethodPost {
			var body struct {
				Persona string `json:"persona"`
			}
			_ = readJSON(r, &body)
			prof, ok := profiles.Resolve(body.Persona)
			if !ok {
				writeErr(w, http.StatusBadRequest, "unknown persona")
				return
			}
			tab, err := mgr.CreateTab(prof.ID, "")
			if err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			defer mgr.DeleteTab(tab.ID)
			snap, err := tab.Navigate(r.Context(), parityURL, engine.NavigateOptions{MaxRedirects: 2})
			if err != nil {
				writeErr(w, mapFetchErrorStatus(err), err.Error())
				return
			}
			var echoData map[string]any
			_ = json.Unmarshal([]byte(snap.BodyText), &echoData)
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":           true,
				"persona":      prof.ID,
				"expected_h2":  prof.AkamaiString(),
				"expected_ja4": prof.ExpectedJA4Prefix,
				"status_code":  snap.StatusCode,
				"proto":        snap.Proto,
				"tls_cipher":   snap.TLSCipher,
				"echo":         echoData,
			})
			return
		}

		if p == "/api/v1/tabs" && r.Method == http.MethodPost {
			var body struct {
				Persona string `json:"persona"`
				Proxy   string `json:"proxy"`
			}
			if err := readJSON(r, &body); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			tab, err := mgr.CreateTab(body.Persona, body.Proxy)
			if err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusCreated, map[string]any{
				"ok":        true,
				"tab_id":    tab.ID,
				"persona":   tab.Persona.ID,
				"navigator": tab.Persona.Navigator,
				"akamai_h2": tab.Persona.AkamaiString(),
			})
			return
		}

		if p == "/api/v1/tabs/import" && r.Method == http.MethodPost {
			var body engine.SavedTabState
			if err := readJSON(r, &body); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			tab, err := mgr.CreateTab(body.PersonaID, "")
			if err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			if err := tab.RestoreState(body); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusCreated, map[string]any{
				"ok":     true,
				"tab_id": tab.ID,
				"state":  tab.SaveState(),
			})
			return
		}

		if strings.HasPrefix(p, "/api/v1/tabs/") {
			rest := strings.TrimPrefix(p, "/api/v1/tabs/")
			seg := strings.SplitN(rest, "/", 2)
			tabID := seg[0]
			action := ""
			if len(seg) == 2 {
				action = seg[1]
			}
			tab, ok := mgr.GetTab(tabID)
			if !ok {
				writeErr(w, http.StatusNotFound, "tab session not found or expired")
				return
			}

			switch {
			case action == "" && r.Method == http.MethodGet:
				writeJSON(w, http.StatusOK, map[string]any{
					"ok":       true,
					"tab_id":   tab.ID,
					"persona":  tab.Persona.ID,
					"snapshot": tab.LastSnapshot,
					"state":    tab.SaveState(),
				})
				return
			case action == "" && r.Method == http.MethodDelete:
				mgr.DeleteTab(tabID)
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": tabID})
				return
			case action == "navigate" && r.Method == http.MethodPost:
				var body struct {
					URL               string            `json:"url"`
					FollowMetaRefresh bool              `json:"follow_meta_refresh"`
					PrewarmAssets     bool              `json:"prewarm_assets"`
					ForceHTTP1        bool              `json:"force_http1"`
					ExtraHeaders      map[string]string `json:"extra_headers"`
				}
				if err := readJSON(r, &body); err != nil {
					writeErr(w, http.StatusBadRequest, err.Error())
					return
				}
				snap, err := tab.Navigate(r.Context(), body.URL, engine.NavigateOptions{
					FollowMetaRefresh: body.FollowMetaRefresh,
					PrewarmAssets:     body.PrewarmAssets,
					ForceHTTP1:        body.ForceHTTP1,
					ExtraHeaders:      body.ExtraHeaders,
				})
				if err != nil {
					writeErr(w, mapFetchErrorStatus(err), err.Error())
					return
				}
				writeJSON(w, http.StatusOK, snap)
				return
			case action == "fetch" && r.Method == http.MethodPost:
				var body struct {
					Method      string            `json:"method"`
					URL         string            `json:"url"`
					Headers     map[string]string `json:"headers"`
					ContentType string            `json:"content_type"`
					Body        string            `json:"body"`
					ForceHTTP1  bool              `json:"force_http1"`
				}
				if err := readJSON(r, &body); err != nil {
					writeErr(w, http.StatusBadRequest, err.Error())
					return
				}
				snap, err := tab.Fetch(r.Context(), engine.FetchOptions{
					Method:      body.Method,
					URL:         body.URL,
					Headers:     body.Headers,
					ContentType: body.ContentType,
					Body:        []byte(body.Body),
					ForceHTTP1:  body.ForceHTTP1,
				})
				if err != nil {
					writeErr(w, mapFetchErrorStatus(err), err.Error())
					return
				}
				writeJSON(w, http.StatusOK, snap)
				return
			case action == "form" && r.Method == http.MethodPost:
				var body struct {
					FormIndex int               `json:"form_index"`
					Fields    map[string]string `json:"fields"`
				}
				if err := readJSON(r, &body); err != nil {
					writeErr(w, http.StatusBadRequest, err.Error())
					return
				}
				snap, err := tab.SubmitForm(r.Context(), body.FormIndex, body.Fields)
				if err != nil {
					writeErr(w, mapFetchErrorStatus(err), err.Error())
					return
				}
				writeJSON(w, http.StatusOK, snap)
				return
			case action == "click" && r.Method == http.MethodPost:
				var body struct {
					LinkIndex int `json:"link_index"`
				}
				if err := readJSON(r, &body); err != nil {
					writeErr(w, http.StatusBadRequest, err.Error())
					return
				}
				snap, err := tab.ClickLink(r.Context(), body.LinkIndex)
				if err != nil {
					writeErr(w, mapFetchErrorStatus(err), err.Error())
					return
				}
				writeJSON(w, http.StatusOK, snap)
				return
			case action == "back" && r.Method == http.MethodPost:
				snap, err := tab.Back(r.Context())
				if err != nil {
					writeErr(w, http.StatusBadRequest, err.Error())
					return
				}
				writeJSON(w, http.StatusOK, snap)
				return
			case action == "forward" && r.Method == http.MethodPost:
				snap, err := tab.Forward(r.Context())
				if err != nil {
					writeErr(w, http.StatusBadRequest, err.Error())
					return
				}
				writeJSON(w, http.StatusOK, snap)
				return
			case action == "reload" && r.Method == http.MethodPost:
				snap, err := tab.Reload(r.Context())
				if err != nil {
					writeErr(w, http.StatusBadRequest, err.Error())
					return
				}
				writeJSON(w, http.StatusOK, snap)
				return
			case action == "persona" && r.Method == http.MethodPost:
				var body struct {
					Persona string `json:"persona"`
				}
				if err := readJSON(r, &body); err != nil {
					writeErr(w, http.StatusBadRequest, err.Error())
					return
				}
				if err := tab.SetPersona(body.Persona); err != nil {
					writeErr(w, http.StatusBadRequest, err.Error())
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{
					"ok":        true,
					"persona":   tab.Persona.ID,
					"navigator": tab.Persona.Navigator,
					"akamai_h2": tab.Persona.AkamaiString(),
				})
				return
			case action == "selector" && r.Method == http.MethodPost:
				var body struct {
					Selector string `json:"selector"`
				}
				if err := readJSON(r, &body); err != nil {
					writeErr(w, http.StatusBadRequest, err.Error())
					return
				}
				matches := tab.QuerySelector(body.Selector)
				writeJSON(w, http.StatusOK, map[string]any{
					"ok":       true,
					"selector": body.Selector,
					"count":    len(matches),
					"matches":  matches,
				})
				return
			case action == "cookies" && r.Method == http.MethodDelete:
				q := r.URL.Query()
				if name := q.Get("name"); name != "" {
					tab.Jar.Delete(q.Get("domain"), q.Get("path"), name)
				} else {
					tab.Jar.Clear()
				}
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cookies": tab.Jar.Export(time.Now())})
				return
			case action == "har" && r.Method == http.MethodGet:
				w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", tab.ID+".har"))
				writeJSON(w, http.StatusOK, tab.ExportHAR())
				return
			case action == "state" && r.Method == http.MethodGet:
				writeJSON(w, http.StatusOK, tab.SaveState())
				return
			}
		}

		if strings.HasPrefix(p, "/api/") {
			writeErr(w, http.StatusNotFound, "unknown API route")
			return
		}

		serveSPA(w, r, staticFS)
	})
}

func mapFetchErrorStatus(err error) int {
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "blocked") || strings.Contains(msg, "invalid") {
		return http.StatusBadRequest
	}
	return http.StatusBadGateway
}

func serveSPA(w http.ResponseWriter, r *http.Request, staticFS fs.FS) {
	if staticFS == nil {
		http.Error(w, "UI unavailable", http.StatusNotFound)
		return
	}
	clean := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if clean == "" || clean == "." {
		clean = "index.html"
	}
	data, err := fs.ReadFile(staticFS, clean)
	if err != nil {
		clean = "index.html"
		data, err = fs.ReadFile(staticFS, clean)
		if err != nil {
			http.Error(w, "UI unavailable", http.StatusNotFound)
			return
		}
	}
	switch {
	case strings.HasSuffix(clean, ".html"):
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
	case strings.HasSuffix(clean, ".js"):
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	case strings.HasSuffix(clean, ".css"):
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	case strings.HasSuffix(clean, ".svg"):
		w.Header().Set("Content-Type", "image/svg+xml")
	case strings.HasSuffix(clean, ".json"):
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
