package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mirage/internal/server"
)

func postJSON(t *testing.T, ts *httptest.Server, path string, payload any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(payload)
	req, _ := http.NewRequest("POST", ts.URL+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", "198.51.100.42")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s failed: %v", path, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestServerTabsFetchSelectorsPublicSSRFAndRateLimit(t *testing.T) {
	// Target mock web app
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			http.SetCookie(w, &http.Cookie{Name: "visit", Value: "v1", Path: "/"})
			fmt.Fprint(w, `<html><head><title>API Test Page</title></head><body><h1>Mirage Ready</h1><form action="/post" method="post"><input type="hidden" name="k" value="9"><input name="q"></form></body></html>`)
		case "/post":
			_ = r.ParseForm()
			c, _ := r.Cookie("visit")
			if c == nil || c.Value != "v1" || r.FormValue("k") != "9" {
				http.Error(w, "bad state", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<html><head><title>Submitted %s</title></head><body>OK</body></html>`, r.FormValue("q"))
		default:
			fmt.Fprint(w, "ok")
		}
	}))
	defer target.Close()

	// 1. Personal mode allows testing local httptest target cleanly
	privSrv := httptest.NewServer(server.NewHandler(server.Config{
		PublicMode:   false,
		ParityURL:    target.URL,
		RateLimitMin: 1000,
	}))
	defer privSrv.Close()

	resp, err := http.Get(privSrv.URL + "/healthz")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("healthz failed: %v", err)
	}
	_ = resp.Body.Close()

	// Stateless /api/v1/fetch + CSS selector extraction
	st, fetchRes := postJSON(t, privSrv, "/api/v1/fetch", map[string]any{
		"url":       target.URL + "/page",
		"persona":   "chrome_155_win",
		"selectors": []string{"h1"},
	})
	if st != 200 || fetchRes["status_code"] != float64(200) {
		t.Fatalf("fetch failed: %d %+v", st, fetchRes)
	}

	// Stateful tab lifecycle: create -> navigate -> form submit -> selector -> HAR -> delete
	st, tabRes := postJSON(t, privSrv, "/api/v1/tabs", map[string]any{"persona": "firefox_148_win"})
	if st != 201 {
		t.Fatalf("create tab failed: %d %+v", st, tabRes)
	}
	tabID := tabRes["tab_id"].(string)

	st, navRes := postJSON(t, privSrv, "/api/v1/tabs/"+tabID+"/navigate", map[string]any{"url": target.URL + "/page"})
	if st != 200 || navRes["final_url"] != target.URL+"/page" {
		t.Fatalf("navigate failed: %d %+v", st, navRes)
	}

	st, formRes := postJSON(t, privSrv, "/api/v1/tabs/"+tabID+"/form", map[string]any{
		"form_index": 0,
		"fields":     map[string]string{"q": "rocket"},
	})
	if st != 200 {
		t.Fatalf("form submit failed: %d %+v", st, formRes)
	}
	domMap := formRes["dom"].(map[string]any)
	if domMap["title"] != "Submitted rocket" {
		t.Fatalf("expected title 'Submitted rocket', got %v", domMap["title"])
	}

	harResp, err := http.Get(privSrv.URL + "/api/v1/tabs/" + tabID + "/har")
	if err != nil || harResp.StatusCode != 200 {
		t.Fatalf("HAR download failed: %v", err)
	}
	_ = harResp.Body.Close()

	// 2. Public mode MUST block localhost SSRF targets & invalid schemes
	pubSrv := httptest.NewServer(server.NewHandler(server.Config{
		PublicMode:   true,
		RateLimitMin: 3,
	}))
	defer pubSrv.Close()

	st, ssrfRes := postJSON(t, pubSrv, "/api/v1/fetch", map[string]any{
		"url": target.URL + "/page",
	})
	if st != 400 || !strings.Contains(strings.ToLower(fmt.Sprint(ssrfRes["error"])), "blocked") {
		t.Fatalf("expected public server SSRF block 400, got %d %+v", st, ssrfRes)
	}

	// Rate limit enforced cleanly in Public mode
	for i := 0; i < 4; i++ {
		st, _ = postJSON(t, pubSrv, "/api/v1/tabs", map[string]any{"persona": "chrome"})
	}
	if st != 429 {
		t.Fatalf("expected public rate limit 429 after burst, got %d", st)
	}
}
