package engine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mirage/internal/engine"
	"mirage/internal/profiles"
)

func TestStatefulVirtualTabNavigationFormsCookiesHistoryAndHAR(t *testing.T) {
	var mux http.ServeMux
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "sid", Value: "sess_xyz", Path: "/", HttpOnly: true})
		http.Redirect(w, r, "/login", http.StatusFound)
	})
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Referrer-Policy", "same-origin")
		if r.Method == "GET" {
			fmt.Fprint(w, `<html><head><title>Sign In</title></head><body>
				<form action="/submit-login" method="post">
					<input type="hidden" name="csrf" value="csrf_tok_77">
					<input type="text" name="username" value="">
					<button type="submit">Go</button>
				</form>
				<a href="/api/profile">Profile API</a>
			</body></html>`)
			return
		}
		http.Error(w, "method", http.StatusMethodNotAllowed)
	})
	mux.HandleFunc("/submit-login", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			http.Error(w, "want POST", http.StatusBadRequest)
			return
		}
		c, err := r.Cookie("sid")
		if err != nil || c.Value != "sess_xyz" {
			http.Error(w, "missing cookie", http.StatusUnauthorized)
			return
		}
		_ = r.ParseForm()
		if r.FormValue("csrf") != "csrf_tok_77" || r.FormValue("username") != "alice" {
			http.Error(w, fmt.Sprintf("bad form csrf=%q user=%q", r.FormValue("csrf"), r.FormValue("username")), http.StatusForbidden)
			return
		}
		if r.Header.Get("Sec-Fetch-Mode") != "navigate" || r.Header.Get("Referer") == "" {
			http.Error(w, "missing browser navigation headers", http.StatusBadRequest)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "authed_user", Value: "alice", Path: "/"})
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
	})
	mux.HandleFunc("/dashboard", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			http.Error(w, "303 must switch POST to GET", http.StatusMethodNotAllowed)
			return
		}
		c, _ := r.Cookie("authed_user")
		if c == nil || c.Value != "alice" {
			http.Error(w, "not authed", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><head><title>Welcome Alice</title></head><body><h1>Logged In</h1></body></html>`)
	})
	mux.HandleFunc("/api/profile", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Sec-Fetch-Mode") != "cors" {
			http.Error(w, "expected cors mode", http.StatusBadRequest)
			return
		}
		c, _ := r.Cookie("authed_user")
		user := ""
		if c != nil {
			user = c.Value
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(fmt.Sprintf(`{"user":%q}`, user)))
	})

	srv := httptest.NewServer(&mux)
	defer srv.Close()

	mgr := engine.NewManager(engine.ManagerConfig{RestrictPrivateNet: false})
	tab, err := mgr.CreateTab("chrome_155_win", "")
	if err != nil {
		t.Fatalf("create tab: %v", err)
	}

	// 1. Navigate to / (follows 302 -> /login)
	snap1, err := tab.Navigate(context.Background(), srv.URL+"/", engine.NavigateOptions{})
	if err != nil {
		t.Fatalf("navigate failed: %v", err)
	}
	if snap1.FinalURL != srv.URL+"/login" || snap1.DOM.Title != "Sign In" || len(snap1.DOM.Forms) != 1 {
		t.Fatalf("unexpected initial state: url=%s title=%q forms=%d", snap1.FinalURL, snap1.DOM.Title, len(snap1.DOM.Forms))
	}

	// 2. Submit form preserving hidden csrf field and handling 303 POST->GET redirect
	snap2, err := tab.SubmitForm(context.Background(), 0, map[string]string{"username": "alice"})
	if err != nil {
		t.Fatalf("submit form failed: %v", err)
	}
	if snap2.FinalURL != srv.URL+"/dashboard" || snap2.DOM.Title != "Welcome Alice" {
		t.Fatalf("expected /dashboard Welcome Alice, got %s %q", snap2.FinalURL, snap2.DOM.Title)
	}

	// 3. History Back -> /login, Forward -> /dashboard
	if !tab.CanBack() {
		t.Fatalf("expected CanBack true")
	}
	backSnap, err := tab.Back(context.Background())
	if err != nil || backSnap.FinalURL != srv.URL+"/login" {
		t.Fatalf("Back failed: err=%v snap=%+v", err, backSnap)
	}
	fwdSnap, err := tab.Forward(context.Background())
	if err != nil || fwdSnap.FinalURL != srv.URL+"/dashboard" {
		t.Fatalf("Forward failed: err=%v snap=%+v", err, fwdSnap)
	}

	// 4. Same-origin XHR/Fetch sends cors headers + session cookies
	apiSnap, err := tab.Fetch(context.Background(), engine.FetchOptions{
		Method: "GET",
		URL:    srv.URL + "/api/profile",
	})
	if err != nil {
		t.Fatalf("fetch failed: %v", err)
	}
	if !strings.Contains(apiSnap.BodyText, `"user":"alice"`) {
		t.Fatalf("expected authenticated API JSON, got %q", apiSnap.BodyText)
	}

	// 5. HAR 1.2 export & portable session Save/Restore
	harJSON, err := json.Marshal(tab.ExportHAR())
	if err != nil || !strings.Contains(string(harJSON), `"version":"1.2"`) {
		t.Fatalf("expected valid HAR 1.2 export, got err=%v", err)
	}

	saved := tab.SaveState()
	tab2, _ := mgr.CreateTab(profiles.Default().ID, "")
	if err := tab2.RestoreState(saved); err != nil {
		t.Fatalf("restore state failed: %v", err)
	}
	apiSnap2, err := tab2.Fetch(context.Background(), engine.FetchOptions{
		Method: "GET",
		URL:    srv.URL + "/api/profile",
	})
	if err != nil || !strings.Contains(apiSnap2.BodyText, `"user":"alice"`) {
		t.Fatalf("restored tab lost cookie/session state: err=%v body=%q", err, apiSnap2.BodyText)
	}
}
