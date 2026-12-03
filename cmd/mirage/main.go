package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"mirage/internal/engine"
	"mirage/internal/profiles"
	"mirage/internal/server"
)

const version = "1.0.0"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	cmd := strings.ToLower(os.Args[1])
	switch cmd {
	case "serve":
		runServe(os.Args[2:])
	case "fetch":
		runFetch(os.Args[2:])
	case "browse", "repl":
		runBrowse(os.Args[2:])
	case "diff":
		runDiff(os.Args[2:])
	case "check", "fp-check":
		runCheck(os.Args[2:])
	case "profiles":
		runProfiles()
	case "version", "-v", "--version":
		fmt.Printf("mirage %s\n", version)
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown command %q\n\n", cmd)
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`Mirage — Zero-Browser HTTP/TLS/HTTP-2 Browser Emulator

Usage:
  mirage serve [--host 0.0.0.0] [--port 8080] [--public] [--rate 60]
  mirage fetch <url> [--persona chrome_155_win] [--method GET] [--data ...] [--header K:V] [--markdown] [--json] [--headers] [--select CSS] [--har file.har] [--proxy URL] [--prewarm]
  mirage browse <url> [--persona chrome_155_win] [--proxy URL]
  mirage diff <url> [--personas chrome_155_win,firefox_148_win,safari_26_3_mac,chrome_155_android]
  mirage check [--persona chrome_155_win] [--url https://tls.peet.ws/api/all]
  mirage profiles
  mirage version`)
}

func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	host := fs.String("host", "0.0.0.0", "Listen host")
	portEnv := strings.TrimSpace(os.Getenv("PORT"))
	defaultPort := 8080
	if portEnv != "" {
		if p, err := strconv.Atoi(portEnv); err == nil && p > 0 {
			defaultPort = p
		}
	}
	port := fs.Int("port", defaultPort, "Listen port")
	publicDefault := strings.EqualFold(strings.TrimSpace(os.Getenv("PUBLIC_MODE")), "true")
	publicMode := fs.Bool("public", publicDefault, "Enable public anti-SSRF and rate limits")
	rateMin := fs.Int("rate", 60, "Per-IP requests per minute in public mode")
	maxTabs := fs.Int("max-tabs", 256, "Maximum concurrent virtual tabs")
	_ = fs.Parse(args)

	handler := server.NewHandler(server.Config{
		PublicMode:   *publicMode,
		RateLimitMin: *rateMin,
		MaxTabs:      *maxTabs,
	})
	addr := fmt.Sprintf("%s:%d", *host, *port)
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       90 * time.Second,
	}
	modeStr := "personal"
	if *publicMode {
		modeStr = "public"
	}
	fmt.Printf("Mirage listening on http://%s (mode=%s, profiles=%d)\n", addr, modeStr, len(profiles.List()))
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "Server error: %v\n", err)
		os.Exit(1)
	}
}

type multiHeader []string

func (m *multiHeader) String() string { return strings.Join(*m, ", ") }
func (m *multiHeader) Set(v string) error {
	*m = append(*m, v)
	return nil
}

func runFetch(args []string) {
	fs := flag.NewFlagSet("fetch", flag.ExitOnError)
	persona := fs.String("persona", "chrome_155_win", "Browser persona ID or alias")
	method := fs.String("method", "GET", "HTTP method")
	data := fs.String("data", "", "Request body")
	contentType := fs.String("content-type", "application/json", "Content-Type when --data is provided")
	var hdrFlags multiHeader
	fs.Var(&hdrFlags, "header", "Extra header K:V (repeatable)")
	asMarkdown := fs.Bool("markdown", false, "Output clean Markdown")
	asJSON := fs.Bool("json", false, "Output full JSON snapshot")
	showHeaders := fs.Bool("headers", false, "Show sent & response headers")
	selector := fs.String("select", "", "Run CSS selector query on HTML")
	harOut := fs.String("har", "", "Write HAR 1.2 trace to path")
	proxyURL := fs.String("proxy", "", "Optional http/https/socks5 proxy URL")
	prewarm := fs.Bool("prewarm", false, "Prewarm same-origin stylesheets over H2")
	_ = fs.Parse(args)

	targetURL := fs.Arg(0)
	if targetURL == "" {
		fmt.Fprintln(os.Stderr, "Error: URL required")
		os.Exit(1)
	}

	mgr := engine.NewManager(engine.ManagerConfig{RestrictPrivateNet: false})
	tab, err := mgr.CreateTab(*persona, *proxyURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	extra := make(map[string]string)
	for _, raw := range hdrFlags {
		if k, v, ok := strings.Cut(raw, ":"); ok {
			extra[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}

	opts := engine.NavigateOptions{
		PrewarmAssets:     *prewarm,
		FollowMetaRefresh: true,
		ExtraHeaders:      extra,
		MethodOverride:    *method,
	}
	if *data != "" {
		opts.Body = []byte(*data)
		opts.ContentType = *contentType
	}

	snap, err := tab.Navigate(context.Background(), targetURL, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Fetch failed: %v\n", err)
		os.Exit(1)
	}

	if *harOut != "" {
		b, _ := json.MarshalIndent(tab.ExportHAR(), "", "  ")
		_ = os.WriteFile(*harOut, b, 0o600)
	}

	if *selector != "" {
		matches := tab.QuerySelector(*selector)
		b, _ := json.MarshalIndent(matches, "", "  ")
		fmt.Println(string(b))
		return
	}

	if *asJSON {
		b, _ := json.MarshalIndent(snap, "", "  ")
		fmt.Println(string(b))
		return
	}

	if *showHeaders {
		fmt.Printf("[%s] %s -> %s (%s | %s | TLS %s | %.1fms)\n",
			snap.PersonaID, snap.Method, snap.FinalURL, snap.Status, snap.Proto, snap.TLSCipher, snap.Timings.TotalMS)
		fmt.Printf("Akamai H2: %s\n", snap.AkamaiH2)
		fmt.Println("--- Sent Headers ---")
		fmt.Printf("Pseudo: %v\n", snap.SentPseudoOrder)
		for _, h := range snap.SentHeaders {
			fmt.Printf("  %s: %s\n", h.Name, h.Value)
		}
		fmt.Println("--- Response Headers ---")
		for _, h := range snap.ResponseHeaders {
			fmt.Printf("  %s: %s\n", h.Name, h.Value)
		}
		fmt.Println()
	}

	if *asMarkdown && snap.DOM.Markdown != "" {
		fmt.Println(snap.DOM.Markdown)
		return
	}
	fmt.Println(snap.BodyText)
}

func runBrowse(args []string) {
	fs := flag.NewFlagSet("browse", flag.ExitOnError)
	persona := fs.String("persona", "chrome_155_win", "Browser persona ID")
	proxyURL := fs.String("proxy", "", "Proxy URL")
	_ = fs.Parse(args)

	mgr := engine.NewManager(engine.ManagerConfig{RestrictPrivateNet: false})
	tab, err := mgr.CreateTab(*persona, *proxyURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	if u := fs.Arg(0); u != "" {
		snap, err := tab.Navigate(context.Background(), u, engine.NavigateOptions{FollowMetaRefresh: true})
		if err != nil {
			fmt.Fprintf(os.Stderr, "Navigate error: %v\n", err)
		} else {
			printBriefSnap(snap)
		}
	}

	fmt.Println("Commands: go <url> | links | click <n> | forms | submit <n> [k=v...] | select <css> | md | cookies | back | forward | reload | persona <id> | har <file> | save <file> | load <file> | quit")
	scanner := bufio.NewScanner(os.Stdin)
	for {
		fmt.Print("mirage> ")
		if !scanner.Scan() {
			break
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		switch parts[0] {
		case "quit", "exit", "q":
			return
		case "go":
			if len(parts) < 2 {
				continue
			}
			snap, err := tab.Navigate(context.Background(), parts[1], engine.NavigateOptions{FollowMetaRefresh: true})
			if err != nil {
				fmt.Println("ERR:", err)
			} else {
				printBriefSnap(snap)
			}
		case "back":
			if snap, err := tab.Back(context.Background()); err != nil {
				fmt.Println("ERR:", err)
			} else {
				printBriefSnap(snap)
			}
		case "forward":
			if snap, err := tab.Forward(context.Background()); err != nil {
				fmt.Println("ERR:", err)
			} else {
				printBriefSnap(snap)
			}
		case "reload":
			if snap, err := tab.Reload(context.Background()); err != nil {
				fmt.Println("ERR:", err)
			} else {
				printBriefSnap(snap)
			}
		case "persona":
			if len(parts) >= 2 {
				if err := tab.SetPersona(parts[1]); err != nil {
					fmt.Println("ERR:", err)
				} else {
					fmt.Println("Persona:", tab.Persona.ID)
				}
			}
		case "links":
			if tab.LastSnapshot != nil {
				for _, l := range tab.LastSnapshot.DOM.Links {
					if l.Index >= 30 {
						fmt.Printf("... (%d total links)\n", len(tab.LastSnapshot.DOM.Links))
						break
					}
					fmt.Printf("[%d] %s -> %s\n", l.Index, l.Text, l.URL)
				}
			}
		case "click":
			if len(parts) >= 2 {
				idx, _ := strconv.Atoi(parts[1])
				if snap, err := tab.ClickLink(context.Background(), idx); err != nil {
					fmt.Println("ERR:", err)
				} else {
					printBriefSnap(snap)
				}
			}
		case "forms":
			if tab.LastSnapshot != nil {
				for _, f := range tab.LastSnapshot.DOM.Forms {
					fmt.Printf("Form [%d] %s %s\n", f.Index, f.Method, f.Action)
					for _, fld := range f.Fields {
						fmt.Printf("  - %s (%s) = %q\n", fld.Name, fld.Type, fld.Value)
					}
				}
			}
		case "submit":
			if len(parts) >= 2 {
				idx, _ := strconv.Atoi(parts[1])
				ov := map[string]string{}
				for _, kv := range parts[2:] {
					if k, v, ok := strings.Cut(kv, "="); ok {
						ov[k] = v
					}
				}
				if snap, err := tab.SubmitForm(context.Background(), idx, ov); err != nil {
					fmt.Println("ERR:", err)
				} else {
					printBriefSnap(snap)
				}
			}
		case "select":
			if len(parts) >= 2 {
				sel := strings.Join(parts[1:], " ")
				for _, m := range tab.QuerySelector(sel) {
					fmt.Printf("[%d] <%s> %s\n", m.Index, m.Tag, m.Text)
				}
			}
		case "md":
			if tab.LastSnapshot != nil {
				fmt.Println(tab.LastSnapshot.DOM.Markdown)
			}
		case "cookies":
			for _, c := range tab.Jar.Export(time.Now()) {
				fmt.Printf("%s=%s (domain=%s path=%s samesite=%s secure=%v httponly=%v)\n",
					c.Name, c.Value, c.Domain, c.Path, c.SameSite.String(), c.Secure, c.HTTPOnly)
			}
		case "har":
			if len(parts) >= 2 {
				b, _ := json.MarshalIndent(tab.ExportHAR(), "", "  ")
				_ = os.WriteFile(parts[1], b, 0o600)
				fmt.Println("Saved HAR ->", parts[1])
			}
		case "save":
			if len(parts) >= 2 {
				b, _ := json.MarshalIndent(tab.SaveState(), "", "  ")
				_ = os.WriteFile(parts[1], b, 0o600)
				fmt.Println("Saved state ->", parts[1])
			}
		case "load":
			if len(parts) >= 2 {
				b, err := os.ReadFile(parts[1])
				if err == nil {
					var st engine.SavedTabState
					if json.Unmarshal(b, &st) == nil {
						_ = tab.RestoreState(st)
						fmt.Println("Restored state <-", parts[1])
					}
				}
			}
		}
	}
}

func printBriefSnap(s *engine.TabSnapshot) {
	fmt.Printf("[%d %s] %s (%s · %.1fms · %d links · %d forms) Title: %s\n",
		s.StatusCode, s.Proto, s.FinalURL, s.PersonaID, s.Timings.TotalMS, len(s.DOM.Links), len(s.DOM.Forms), s.DOM.Title)
	if s.Signals.ChallengeDetected {
		fmt.Printf("  [!] Signal: %s (%v)\n", s.Signals.Provider, s.Signals.Signals)
	}
}

func runDiff(args []string) {
	fs := flag.NewFlagSet("diff", flag.ExitOnError)
	personasFlag := fs.String("personas", "", "Comma-separated personas")
	_ = fs.Parse(args)
	targetURL := fs.Arg(0)
	if targetURL == "" {
		fmt.Fprintln(os.Stderr, "Error: URL required")
		os.Exit(1)
	}
	var ids []string
	if *personasFlag != "" {
		for _, p := range strings.Split(*personasFlag, ",") {
			if tr := strings.TrimSpace(p); tr != "" {
				ids = append(ids, tr)
			}
		}
	}
	mgr := engine.NewManager(engine.ManagerConfig{RestrictPrivateNet: false})
	rows := mgr.DiffPersonas(context.Background(), targetURL, ids)
	for _, r := range rows {
		if r.Error != "" {
			fmt.Printf("%-18s ERROR: %s\n", r.PersonaID, r.Error)
			continue
		}
		fmt.Printf("%-18s %d %-5s %.1fms  size=%-7d  akamai=%s  title=%q\n",
			r.PersonaID, r.StatusCode, r.Proto, r.TotalMS, r.DecodedSize, r.AkamaiH2, r.Title)
	}
}

func runCheck(args []string) {
	fs := flag.NewFlagSet("check", flag.ExitOnError)
	persona := fs.String("persona", "chrome_155_win", "Persona to test")
	echoURL := fs.String("url", "https://tls.peet.ws/api/all", "Fingerprint echo URL")
	_ = fs.Parse(args)

	mgr := engine.NewManager(engine.ManagerConfig{RestrictPrivateNet: false})
	tab, err := mgr.CreateTab(*persona, "")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	snap, err := tab.Navigate(context.Background(), *echoURL, engine.NavigateOptions{})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Parity check failed: %v\n", err)
		os.Exit(1)
	}
	var parsed map[string]any
	_ = json.Unmarshal([]byte(snap.BodyText), &parsed)
	tlsM, _ := parsed["tls"].(map[string]any)
	h2M, _ := parsed["http2"].(map[string]any)
	fmt.Printf("Persona:         %s\n", snap.PersonaID)
	fmt.Printf("Protocol:        %s (%s)\n", snap.Proto, snap.TLSCipher)
	fmt.Printf("Observed JA4:    %v\n", tlsM["ja4"])
	fmt.Printf("Observed JA3:    %v\n", tlsM["ja3_hash"])
	fmt.Printf("Expected H2:     %s\n", snap.AkamaiH2)
	fmt.Printf("Observed H2:     %v\n", h2M["akamai_fingerprint"])
	fmt.Printf("H2 Akamai Hash:  %v\n", h2M["akamai_fingerprint_hash"])
}

func runProfiles() {
	for _, p := range profiles.Summaries() {
		fmt.Printf("%-18s %-26s H2=%-44s CH=%v\n", p.ID, p.Name, p.AkamaiH2, p.ClientHints)
	}
}
