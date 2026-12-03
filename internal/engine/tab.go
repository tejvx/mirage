package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"mime/multipart"
	"net/url"
	"strings"
	"sync"
	"time"

	"mirage/internal/cookies"
	"mirage/internal/dom"
	"mirage/internal/har"
	"mirage/internal/profiles"
	"mirage/internal/wire"
)

type ManagerConfig struct {
	RestrictPrivateNet bool
	MaxTabs            int
	IdleTTL            time.Duration
	MaxBodyBytes       int64
}

type Manager struct {
	cfg       ManagerConfig
	transport *wire.Transport
	mu        sync.RWMutex
	tabs      map[string]*Tab
}

func NewManager(cfg ManagerConfig) *Manager {
	if cfg.MaxTabs <= 0 {
		cfg.MaxTabs = 256
	}
	if cfg.IdleTTL <= 0 {
		cfg.IdleTTL = 45 * time.Minute
	}
	return &Manager{
		cfg: cfg,
		transport: wire.NewTransport(wire.Options{
			RestrictPrivateNet: cfg.RestrictPrivateNet,
			MaxBodyBytes:       cfg.MaxBodyBytes,
		}),
		tabs: make(map[string]*Tab),
	}
}

func randomID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func (m *Manager) CreateTab(personaID string, proxyRaw string) (*Tab, error) {
	prof, ok := profiles.Resolve(personaID)
	if !ok {
		return nil, fmt.Errorf("unknown browser persona %q", personaID)
	}
	var proxyURL *url.URL
	if strings.TrimSpace(proxyRaw) != "" {
		if m.cfg.RestrictPrivateNet {
			return nil, fmt.Errorf("custom proxy URLs are disabled in public hosted mode")
		}
		pu, err := url.Parse(strings.TrimSpace(proxyRaw))
		if err != nil {
			return nil, fmt.Errorf("invalid proxy URL: %w", err)
		}
		proxyURL = pu
	}

	tab := &Tab{
		ID:             randomID("tab"),
		Persona:        prof,
		Jar:            cookies.NewJar(),
		LocalStorage:   make(map[string]map[string]string),
		SessionStorage: make(map[string]map[string]string),
		HistoryIdx:     -1,
		ProxyURL:       proxyURL,
		LastActive:     time.Now(),
		transport:      m.transport,
	}

	m.mu.Lock()
	if len(m.tabs) >= m.cfg.MaxTabs {
		m.evictOldestLocked()
	}
	m.tabs[tab.ID] = tab
	m.mu.Unlock()
	return tab, nil
}

func (m *Manager) evictOldestLocked() {
	now := time.Now()
	var oldestID string
	var oldestTime time.Time
	for id, t := range m.tabs {
		t.mu.Lock()
		la := t.LastActive
		t.mu.Unlock()
		if now.Sub(la) > m.cfg.IdleTTL {
			delete(m.tabs, id)
			continue
		}
		if oldestID == "" || la.Before(oldestTime) {
			oldestID = id
			oldestTime = la
		}
	}
	if len(m.tabs) >= m.cfg.MaxTabs && oldestID != "" {
		delete(m.tabs, oldestID)
	}
}

func (m *Manager) GetTab(id string) (*Tab, bool) {
	m.mu.RLock()
	t, ok := m.tabs[id]
	m.mu.RUnlock()
	if ok {
		t.mu.Lock()
		t.LastActive = time.Now()
		t.mu.Unlock()
	}
	return t, ok
}

func (m *Manager) DeleteTab(id string) bool {
	m.mu.Lock()
	_, ok := m.tabs[id]
	delete(m.tabs, id)
	m.mu.Unlock()
	return ok
}

func (m *Manager) CleanupIdle() int {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	removed := 0
	for id, t := range m.tabs {
		t.mu.Lock()
		la := t.LastActive
		t.mu.Unlock()
		if now.Sub(la) > m.cfg.IdleTTL {
			delete(m.tabs, id)
			removed++
		}
	}
	return removed
}

type RedirectHop struct {
	Hop        int     `json:"hop"`
	Method     string  `json:"method"`
	URL        string  `json:"url"`
	StatusCode int     `json:"status_code"`
	Location   string  `json:"location,omitempty"`
	Via        string  `json:"via"` // http_redirect | meta_refresh
	TotalMS    float64 `json:"total_ms"`
}

type TabSnapshot struct {
	TabID             string                     `json:"tab_id"`
	PersonaID         string                     `json:"persona_id"`
	PersonaName       string                     `json:"persona_name"`
	Navigator         profiles.NavigatorInfo     `json:"navigator"`
	AkamaiH2          string                     `json:"akamai_h2"`
	JA4Prefix         string                     `json:"expected_ja4_prefix"`
	Method            string                     `json:"method"`
	RequestedURL      string                     `json:"requested_url"`
	FinalURL          string                     `json:"final_url"`
	StatusCode        int                        `json:"status_code"`
	Status            string                     `json:"status"`
	Proto             string                     `json:"proto"`
	RemoteIP          string                     `json:"remote_ip"`
	TLSCipher         string                     `json:"tls_cipher,omitempty"`
	TLSVersion        string                     `json:"tls_version,omitempty"`
	ReusedConn        bool                       `json:"reused_conn"`
	ContentType       string                     `json:"content_type"`
	ContentEncoding   string                     `json:"content_encoding,omitempty"`
	EncodedSize       int64                      `json:"encoded_size"`
	DecodedSize       int64                      `json:"decoded_size"`
	ReferrerPolicy    string                     `json:"referrer_policy"`
	Timings           wire.Timings               `json:"timings"`
	SentPseudoOrder   []string                   `json:"sent_pseudo_order"`
	SentHeaders       []wire.OrderedHeader       `json:"sent_headers"`
	ResponseHeaders   []wire.OrderedHeader       `json:"response_headers"`
	RedirectHops      []RedirectHop              `json:"redirect_hops,omitempty"`
	Signals           dom.PageSignals            `json:"signals"`
	DOM               dom.Document               `json:"dom"`
	BodyText          string                     `json:"body_text,omitempty"`
	IsHTML            bool                       `json:"is_html"`
	IsJSON            bool                       `json:"is_json"`
	Cookies           []cookies.StoredCookie     `json:"cookies"`
	LocalStorage      map[string]string          `json:"local_storage,omitempty"`
	CanBack           bool                       `json:"can_back"`
	CanForward        bool                       `json:"can_forward"`
	HistoryIndex      int                        `json:"history_index"`
	History           []string                   `json:"history"`
	HAREntryCount     int                        `json:"har_entry_count"`
	PrewarmedAssets   int                        `json:"prewarmed_assets"`
	CurlSnippet       string                     `json:"curl_snippet"`
}

type SavedTabState struct {
	PersonaID      string                       `json:"persona_id"`
	CurrentURL     string                       `json:"current_url"`
	ReferrerPolicy string                       `json:"referrer_policy"`
	History        []string                     `json:"history"`
	HistoryIdx     int                          `json:"history_idx"`
	Cookies        []cookies.StoredCookie       `json:"cookies"`
	LocalStorage   map[string]map[string]string `json:"local_storage"`
	SessionStorage map[string]map[string]string `json:"session_storage"`
}

type NavigateOptions struct {
	MaxRedirects      int               `json:"max_redirects"`
	FollowMetaRefresh bool              `json:"follow_meta_refresh"`
	PrewarmAssets     bool              `json:"prewarm_assets"`
	ExtraHeaders      map[string]string `json:"extra_headers,omitempty"`
	ForceHTTP1        bool              `json:"force_http1"`
	RecordHistory     *bool             `json:"record_history,omitempty"`
	RoleOverride      wire.RequestRole  `json:"-"`
	MethodOverride    string            `json:"-"`
	ContentType       string            `json:"-"`
	Body              []byte            `json:"-"`
}

type FetchOptions struct {
	Method       string            `json:"method"`
	URL          string            `json:"url"`
	Headers      map[string]string `json:"headers,omitempty"`
	ContentType  string            `json:"content_type,omitempty"`
	Body         []byte            `json:"body,omitempty"`
	ForceHTTP1   bool              `json:"force_http1,omitempty"`
}

type Tab struct {
	mu             sync.Mutex
	ID             string
	Persona        profiles.BrowserProfile
	Jar            *cookies.Jar
	LocalStorage   map[string]map[string]string
	SessionStorage map[string]map[string]string
	CurrentURL     *url.URL
	ReferrerPolicy string
	History        []string
	HistoryIdx     int
	LastSnapshot   *TabSnapshot
	lastRawBody    []byte
	HAREntries     []har.Entry
	ProxyURL       *url.URL
	LastActive     time.Time
	transport      *wire.Transport
}

func (t *Tab) SetPersona(personaID string) error {
	prof, ok := profiles.Resolve(personaID)
	if !ok {
		return fmt.Errorf("unknown browser persona %q", personaID)
	}
	t.mu.Lock()
	t.Persona = prof
	t.mu.Unlock()
	return nil
}

func (t *Tab) CanBack() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.HistoryIdx > 0
}

func (t *Tab) CanForward() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.HistoryIdx >= 0 && t.HistoryIdx+1 < len(t.History)
}

func (t *Tab) Back(ctx context.Context) (*TabSnapshot, error) {
	t.mu.Lock()
	if t.HistoryIdx <= 0 {
		t.mu.Unlock()
		return nil, fmt.Errorf("no previous history entry")
	}
	t.HistoryIdx--
	target := t.History[t.HistoryIdx]
	t.mu.Unlock()
	recFalse := false
	return t.Navigate(ctx, target, NavigateOptions{RecordHistory: &recFalse})
}

func (t *Tab) Forward(ctx context.Context) (*TabSnapshot, error) {
	t.mu.Lock()
	if t.HistoryIdx < 0 || t.HistoryIdx+1 >= len(t.History) {
		t.mu.Unlock()
		return nil, fmt.Errorf("no forward history entry")
	}
	t.HistoryIdx++
	target := t.History[t.HistoryIdx]
	t.mu.Unlock()
	recFalse := false
	return t.Navigate(ctx, target, NavigateOptions{RecordHistory: &recFalse})
}

func (t *Tab) Reload(ctx context.Context) (*TabSnapshot, error) {
	t.mu.Lock()
	if t.CurrentURL == nil {
		t.mu.Unlock()
		return nil, fmt.Errorf("no active page to reload")
	}
	target := t.CurrentURL.String()
	t.mu.Unlock()
	recFalse := false
	return t.Navigate(ctx, target, NavigateOptions{RecordHistory: &recFalse})
}

func (t *Tab) Navigate(ctx context.Context, rawURL string, opts NavigateOptions) (*TabSnapshot, error) {
	target, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !target.IsAbs() {
		return nil, fmt.Errorf("invalid absolute URL %q", rawURL)
	}
	maxRedirects := opts.MaxRedirects
	if maxRedirects <= 0 {
		maxRedirects = 10
	}
	if maxRedirects > 20 {
		maxRedirects = 20
	}

	t.mu.Lock()
	prof := t.Persona
	proxyURL := t.ProxyURL
	initiator := t.CurrentURL
	refPolicy := t.ReferrerPolicy
	t.LastActive = time.Now()
	t.mu.Unlock()

	curMethod := strings.ToUpper(strings.TrimSpace(opts.MethodOverride))
	if curMethod == "" {
		curMethod = "GET"
	}
	curRole := opts.RoleOverride
	if curRole == "" {
		curRole = wire.RoleNavigate
	}
	curBody := opts.Body
	curCT := opts.ContentType
	curURL := target
	var hops []RedirectHop
	var lastResp *wire.Response
	var parsedDOM dom.Document
	var contentType string
	metaRefreshLeft := 3

	for step := 0; step <= maxRedirects; step++ {
		now := time.Now()
		siteOrigin := initiator
		if siteOrigin == nil {
			siteOrigin = curURL
		}
		cookieHdr := t.Jar.HeaderValue(curURL, cookies.RequestContext{
			IsTopLevelNav: true,
			Method:        curMethod,
			SiteOrigin:    siteOrigin,
		}, now)

		extra := copyStringMap(opts.ExtraHeaders)
		if step > 0 && !isSameOrigin(target, curURL) {
			deleteCaseInsensitive(extra, "authorization")
			deleteCaseInsensitive(extra, "proxy-authorization")
		}

		reqStart := time.Now()
		wResp, err := t.transport.Execute(ctx, prof, wire.RequestSpec{
			Method:         curMethod,
			TargetURL:      curURL,
			InitiatorURL:   initiator,
			Role:           curRole,
			ReferrerPolicy: refPolicy,
			CookieHeader:   cookieHdr,
			ContentType:    curCT,
			Body:           curBody,
			ExtraHeaders:   extra,
			ProxyURL:       proxyURL,
			ForceHTTP1:     opts.ForceHTTP1,
		})
		if err != nil {
			return nil, err
		}

		for _, sc := range wResp.SetCookies {
			t.Jar.SetFromHeader(curURL, sc, now)
		}

		respMap := headersToMap(wResp.ResponseHeaders)
		contentType = respMap["content-type"]
		if rp := strings.TrimSpace(respMap["referrer-policy"]); rp != "" {
			refPolicy = rp
		}

		entry := har.BuildEntry(reqStart, prof.ID, curMethod, curURL.String(), len(curBody), wResp, contentType)
		t.mu.Lock()
		t.HAREntries = append(t.HAREntries, entry)
		if len(t.HAREntries) > 250 {
			t.HAREntries = t.HAREntries[len(t.HAREntries)-250:]
		}
		t.mu.Unlock()

		lastResp = wResp

		// Check HTTP 3xx redirect
		if loc := respMap["location"]; loc != "" && isRedirectStatus(wResp.StatusCode) {
			if step >= maxRedirects {
				break
			}
			locRef, err := url.Parse(loc)
			if err != nil {
				break
			}
			nextURL := curURL.ResolveReference(locRef)
			hops = append(hops, RedirectHop{
				Hop:        len(hops) + 1,
				Method:     curMethod,
				URL:        curURL.String(),
				StatusCode: wResp.StatusCode,
				Location:   nextURL.String(),
				Via:        "http_redirect",
				TotalMS:    wResp.Timings.TotalMS,
			})
			// RFC 9110: 301/302/303 transform POST to GET cleanly; 307/308 preserve method & body
			if wResp.StatusCode == 303 || ((wResp.StatusCode == 301 || wResp.StatusCode == 302) && curMethod == "POST") {
				curMethod = "GET"
				curBody = nil
				curCT = ""
			}
			curRole = wire.RoleNavigate
			initiator = curURL
			curURL = nextURL
			continue
		}

		if looksHTML(contentType, wResp.Body) {
			parsedDOM = dom.Inspect(curURL, wResp.Body)
			if parsedDOM.MetaReferrer != "" {
				refPolicy = parsedDOM.MetaReferrer
			}
			if opts.FollowMetaRefresh && metaRefreshLeft > 0 && parsedDOM.MetaRefreshURL != "" && parsedDOM.MetaRefreshURL != curURL.String() {
				nextURL, parseErr := url.Parse(parsedDOM.MetaRefreshURL)
				if parseErr == nil {
					metaRefreshLeft--
					hops = append(hops, RedirectHop{
						Hop:        len(hops) + 1,
						Method:     curMethod,
						URL:        curURL.String(),
						StatusCode: wResp.StatusCode,
						Location:   nextURL.String(),
						Via:        "meta_refresh",
						TotalMS:    wResp.Timings.TotalMS,
					})
					curMethod = "GET"
					curBody = nil
					curCT = ""
					curRole = wire.RoleNavigate
					initiator = curURL
					curURL = nextURL
					continue
				}
			}
		}
		break
	}

	prewarmed := 0
	if opts.PrewarmAssets && len(parsedDOM.Stylesheets) > 0 {
		prewarmed = t.prewarmResources(ctx, prof, curURL, refPolicy, proxyURL, parsedDOM)
	}

	recordHist := true
	if opts.RecordHistory != nil {
		recordHist = *opts.RecordHistory
	}

	t.mu.Lock()
	t.CurrentURL = curURL
	t.ReferrerPolicy = refPolicy
	if recordHist {
		if t.HistoryIdx+1 < len(t.History) {
			t.History = append([]string(nil), t.History[:t.HistoryIdx+1]...)
		}
		t.History = append(t.History, curURL.String())
		t.HistoryIdx = len(t.History) - 1
	}
	originKey := curURL.Scheme + "://" + curURL.Host
	lsCopy := copyStringMap(t.LocalStorage[originKey])
	histCopy := append([]string(nil), t.History...)
	histIdx := t.HistoryIdx
	harCount := len(t.HAREntries)
	t.mu.Unlock()

	now := time.Now()
	isHTML := looksHTML(contentType, lastResp.Body)
	isJSON := looksJSON(contentType, lastResp.Body)
	bodyText := ""
	if isHTML || isJSON || strings.HasPrefix(strings.ToLower(contentType), "text/") || strings.Contains(strings.ToLower(contentType), "xml") || strings.Contains(strings.ToLower(contentType), "javascript") {
		if len(lastResp.Body) > 512*1024 {
			bodyText = string(lastResp.Body[:512*1024])
		} else {
			bodyText = string(lastResp.Body)
		}
	}

	snap := &TabSnapshot{
		TabID:           t.ID,
		PersonaID:       prof.ID,
		PersonaName:     prof.Name,
		Navigator:       prof.Navigator,
		AkamaiH2:        prof.AkamaiString(),
		JA4Prefix:       prof.ExpectedJA4Prefix,
		Method:          curMethod,
		RequestedURL:    target.String(),
		FinalURL:        curURL.String(),
		StatusCode:      lastResp.StatusCode,
		Status:          lastResp.Status,
		Proto:           lastResp.Proto,
		RemoteIP:        lastResp.RemoteIP,
		TLSCipher:       lastResp.TLSCipher,
		TLSVersion:      lastResp.TLSVersion,
		ReusedConn:      lastResp.ReusedConn,
		ContentType:     contentType,
		ContentEncoding: lastResp.ContentEncoding,
		EncodedSize:     lastResp.EncodedSize,
		DecodedSize:     lastResp.DecodedSize,
		ReferrerPolicy:  refPolicy,
		Timings:         lastResp.Timings,
		SentPseudoOrder: lastResp.SentPseudoOrder,
		SentHeaders:     lastResp.SentHeaders,
		ResponseHeaders: lastResp.ResponseHeaders,
		RedirectHops:    hops,
		Signals:         dom.DetectSignals(lastResp.StatusCode, headersToMap(lastResp.ResponseHeaders), lastResp.Body),
		DOM:             parsedDOM,
		BodyText:        bodyText,
		IsHTML:          isHTML,
		IsJSON:          isJSON,
		Cookies:         t.Jar.Export(now),
		LocalStorage:    lsCopy,
		CanBack:         histIdx > 0,
		CanForward:      histIdx >= 0 && histIdx+1 < len(histCopy),
		HistoryIndex:    histIdx,
		History:         histCopy,
		HAREntryCount:   harCount,
		PrewarmedAssets: prewarmed,
		CurlSnippet:     har.BuildCurlSnippet(curMethod, curURL.String(), lastResp.SentHeaders),
	}

	t.mu.Lock()
	t.lastRawBody = append([]byte(nil), lastResp.Body...)
	t.LastSnapshot = snap
	t.mu.Unlock()
	return snap, nil
}

func (t *Tab) QuerySelector(selector string) []dom.SelectorMatch {
	t.mu.Lock()
	raw := append([]byte(nil), t.lastRawBody...)
	cur := t.CurrentURL
	t.mu.Unlock()
	if len(raw) == 0 {
		return nil
	}
	return dom.QuerySelector(raw, cur, selector)
}

type DiffRow struct {
	PersonaID   string          `json:"persona_id"`
	PersonaName string          `json:"persona_name"`
	StatusCode  int             `json:"status_code"`
	Proto       string          `json:"proto"`
	TLSCipher   string          `json:"tls_cipher,omitempty"`
	FinalURL    string          `json:"final_url"`
	Title       string          `json:"title"`
	DecodedSize int64           `json:"decoded_size"`
	TotalMS     float64         `json:"total_ms"`
	AkamaiH2    string          `json:"akamai_h2"`
	Signals     dom.PageSignals `json:"signals"`
	Error       string          `json:"error,omitempty"`
}

func (m *Manager) DiffPersonas(ctx context.Context, targetURL string, personaIDs []string) []DiffRow {
	if len(personaIDs) == 0 {
		personaIDs = []string{"chrome_155_win", "firefox_148_win", "safari_26_3_mac", "chrome_155_android"}
	}
	if len(personaIDs) > 8 {
		personaIDs = personaIDs[:8]
	}
	out := make([]DiffRow, len(personaIDs))
	var wg sync.WaitGroup
	for i, pid := range personaIDs {
		wg.Add(1)
		go func(idx int, pID string) {
			defer wg.Done()
			prof, ok := profiles.Resolve(pID)
			if !ok {
				out[idx] = DiffRow{PersonaID: pID, Error: "unknown persona"}
				return
			}
			tmp := &Tab{
				ID:        randomID("diff"),
				Persona:   prof,
				Jar:       cookies.NewJar(),
				transport: m.transport,
			}
			snap, err := tmp.Navigate(ctx, targetURL, NavigateOptions{MaxRedirects: 5})
			if err != nil {
				out[idx] = DiffRow{
					PersonaID:   prof.ID,
					PersonaName: prof.Name,
					AkamaiH2:    prof.AkamaiString(),
					Error:       err.Error(),
				}
				return
			}
			out[idx] = DiffRow{
				PersonaID:   prof.ID,
				PersonaName: prof.Name,
				StatusCode:  snap.StatusCode,
				Proto:       snap.Proto,
				TLSCipher:   snap.TLSCipher,
				FinalURL:    snap.FinalURL,
				Title:       snap.DOM.Title,
				DecodedSize: snap.DecodedSize,
				TotalMS:     snap.Timings.TotalMS,
				AkamaiH2:    snap.AkamaiH2,
				Signals:     snap.Signals,
			}
		}(i, pid)
	}
	wg.Wait()
	return out
}

func (t *Tab) prewarmResources(ctx context.Context, prof profiles.BrowserProfile, pageURL *url.URL, refPolicy string, proxyURL *url.URL, doc dom.Document) int {
	limit := 3
	count := 0
	for _, cssURL := range doc.Stylesheets {
		if count >= limit {
			break
		}
		u, err := url.Parse(cssURL)
		if err != nil || !isSameOrigin(pageURL, u) {
			continue
		}
		reqCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		cookieHdr := t.Jar.HeaderValue(u, cookies.RequestContext{IsTopLevelNav: false, Method: "GET", SiteOrigin: pageURL}, time.Now())
		tStart := time.Now()
		res, err := t.transport.Execute(reqCtx, prof, wire.RequestSpec{
			Method:         "GET",
			TargetURL:      u,
			InitiatorURL:   pageURL,
			Role:           wire.RoleSubresource,
			SubresourceAs:  "style",
			ReferrerPolicy: refPolicy,
			CookieHeader:   cookieHdr,
			ProxyURL:       proxyURL,
		})
		cancel()
		if err == nil {
			count++
			t.mu.Lock()
			t.HAREntries = append(t.HAREntries, har.BuildEntry(tStart, prof.ID, "GET", u.String(), 0, res, headersToMap(res.ResponseHeaders)["content-type"]))
			t.mu.Unlock()
		}
	}
	return count
}

func (t *Tab) Fetch(ctx context.Context, opts FetchOptions) (*TabSnapshot, error) {
	u, err := url.Parse(strings.TrimSpace(opts.URL))
	if err != nil || !u.IsAbs() {
		t.mu.Lock()
		cur := t.CurrentURL
		t.mu.Unlock()
		if cur != nil && opts.URL != "" {
			if ref, rErr := url.Parse(strings.TrimSpace(opts.URL)); rErr == nil {
				u = cur.ResolveReference(ref)
			}
		}
	}
	if u == nil || !u.IsAbs() {
		return nil, fmt.Errorf("invalid fetch URL %q", opts.URL)
	}

	method := strings.ToUpper(strings.TrimSpace(opts.Method))
	if method == "" {
		method = "GET"
	}

	t.mu.Lock()
	prof := t.Persona
	cur := t.CurrentURL
	refPol := t.ReferrerPolicy
	proxyURL := t.ProxyURL
	t.LastActive = time.Now()
	t.mu.Unlock()

	now := time.Now()
	siteOrigin := cur
	if siteOrigin == nil {
		siteOrigin = u
	}
	cookieHdr := t.Jar.HeaderValue(u, cookies.RequestContext{
		IsTopLevelNav: false,
		Method:        method,
		SiteOrigin:    siteOrigin,
	}, now)

	tStart := time.Now()
	wResp, err := t.transport.Execute(ctx, prof, wire.RequestSpec{
		Method:         method,
		TargetURL:      u,
		InitiatorURL:   cur,
		Role:           wire.RoleFetch,
		ReferrerPolicy: refPol,
		CookieHeader:   cookieHdr,
		ContentType:    opts.ContentType,
		Body:           opts.Body,
		ExtraHeaders:   opts.Headers,
		ProxyURL:       proxyURL,
		ForceHTTP1:     opts.ForceHTTP1,
	})
	if err != nil {
		return nil, err
	}
	for _, sc := range wResp.SetCookies {
		t.Jar.SetFromHeader(u, sc, now)
	}
	respMap := headersToMap(wResp.ResponseHeaders)
	ct := respMap["content-type"]

	entry := har.BuildEntry(tStart, prof.ID, method, u.String(), len(opts.Body), wResp, ct)
	t.mu.Lock()
	t.HAREntries = append(t.HAREntries, entry)
	harCount := len(t.HAREntries)
	histCopy := append([]string(nil), t.History...)
	histIdx := t.HistoryIdx
	t.mu.Unlock()

	return &TabSnapshot{
		TabID:           t.ID,
		PersonaID:       prof.ID,
		PersonaName:     prof.Name,
		Navigator:       prof.Navigator,
		AkamaiH2:        prof.AkamaiString(),
		JA4Prefix:       prof.ExpectedJA4Prefix,
		Method:          method,
		RequestedURL:    u.String(),
		FinalURL:        u.String(),
		StatusCode:      wResp.StatusCode,
		Status:          wResp.Status,
		Proto:           wResp.Proto,
		RemoteIP:        wResp.RemoteIP,
		TLSCipher:       wResp.TLSCipher,
		TLSVersion:      wResp.TLSVersion,
		ReusedConn:      wResp.ReusedConn,
		ContentType:     ct,
		ContentEncoding: wResp.ContentEncoding,
		EncodedSize:     wResp.EncodedSize,
		DecodedSize:     wResp.DecodedSize,
		ReferrerPolicy:  refPol,
		Timings:         wResp.Timings,
		SentPseudoOrder: wResp.SentPseudoOrder,
		SentHeaders:     wResp.SentHeaders,
		ResponseHeaders: wResp.ResponseHeaders,
		Signals:         dom.DetectSignals(wResp.StatusCode, respMap, wResp.Body),
		BodyText:        string(wResp.Body),
		IsHTML:          looksHTML(ct, wResp.Body),
		IsJSON:          looksJSON(ct, wResp.Body),
		Cookies:         t.Jar.Export(now),
		CanBack:         histIdx > 0,
		CanForward:      histIdx >= 0 && histIdx+1 < len(histCopy),
		HistoryIndex:    histIdx,
		History:         histCopy,
		HAREntryCount:   harCount,
		CurlSnippet:     har.BuildCurlSnippet(method, u.String(), wResp.SentHeaders),
	}, nil
}

func (t *Tab) SubmitForm(ctx context.Context, formIndex int, overrides map[string]string) (*TabSnapshot, error) {
	t.mu.Lock()
	snap := t.LastSnapshot
	t.mu.Unlock()
	if snap == nil {
		return nil, fmt.Errorf("no active page in tab")
	}
	if formIndex < 0 || formIndex >= len(snap.DOM.Forms) {
		return nil, fmt.Errorf("form index %d out of range (page has %d forms)", formIndex, len(snap.DOM.Forms))
	}
	form := snap.DOM.Forms[formIndex]
	values := make(map[string]string, len(form.Fields)+len(overrides))
	var order []string
	for _, f := range form.Fields {
		if f.Name == "" {
			continue
		}
		if _, exists := values[f.Name]; !exists {
			order = append(order, f.Name)
		}
		values[f.Name] = f.Value
	}
	for k, v := range overrides {
		if _, exists := values[k]; !exists {
			order = append(order, k)
		}
		values[k] = v
	}

	formVals := url.Values{}
	for _, k := range order {
		formVals.Set(k, values[k])
	}

	actionURL := form.Action
	if actionURL == "" {
		actionURL = snap.FinalURL
	}
	if strings.EqualFold(form.Method, "GET") {
		parsed, err := url.Parse(actionURL)
		if err != nil {
			return nil, err
		}
		q := parsed.Query()
		for _, k := range order {
			q.Set(k, values[k])
		}
		parsed.RawQuery = q.Encode()
		return t.Navigate(ctx, parsed.String(), NavigateOptions{RoleOverride: wire.RoleForm})
	}

	if strings.Contains(strings.ToLower(form.Enctype), "multipart/form-data") {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for _, k := range order {
			_ = mw.WriteField(k, values[k])
		}
		_ = mw.Close()
		return t.Navigate(ctx, actionURL, NavigateOptions{
			RoleOverride:   wire.RoleForm,
			MethodOverride: "POST",
			ContentType:    mw.FormDataContentType(),
			Body:           buf.Bytes(),
		})
	}

	encoded := formVals.Encode()
	return t.Navigate(ctx, actionURL, NavigateOptions{
		RoleOverride:   wire.RoleForm,
		MethodOverride: "POST",
		ContentType:    "application/x-www-form-urlencoded",
		Body:           []byte(encoded),
	})
}

func (t *Tab) ClickLink(ctx context.Context, linkIndex int) (*TabSnapshot, error) {
	t.mu.Lock()
	snap := t.LastSnapshot
	t.mu.Unlock()
	if snap == nil {
		return nil, fmt.Errorf("no active page in tab")
	}
	if linkIndex < 0 || linkIndex >= len(snap.DOM.Links) {
		return nil, fmt.Errorf("link index %d out of range", linkIndex)
	}
	return t.Navigate(ctx, snap.DOM.Links[linkIndex].URL, NavigateOptions{})
}

func (t *Tab) ExportHAR() har.Archive {
	t.mu.Lock()
	defer t.mu.Unlock()
	return har.NewArchive(t.HAREntries)
}

func (t *Tab) SaveState() SavedTabState {
	t.mu.Lock()
	defer t.mu.Unlock()
	cur := ""
	if t.CurrentURL != nil {
		cur = t.CurrentURL.String()
	}
	ls := make(map[string]map[string]string, len(t.LocalStorage))
	for k, v := range t.LocalStorage {
		ls[k] = copyStringMap(v)
	}
	ss := make(map[string]map[string]string, len(t.SessionStorage))
	for k, v := range t.SessionStorage {
		ss[k] = copyStringMap(v)
	}
	return SavedTabState{
		PersonaID:      t.Persona.ID,
		CurrentURL:     cur,
		ReferrerPolicy: t.ReferrerPolicy,
		History:        append([]string(nil), t.History...),
		HistoryIdx:     t.HistoryIdx,
		Cookies:        t.Jar.Export(time.Now()),
		LocalStorage:   ls,
		SessionStorage: ss,
	}
}

func (t *Tab) RestoreState(st SavedTabState) error {
	if st.PersonaID != "" {
		if err := t.SetPersona(st.PersonaID); err != nil {
			return err
		}
	}
	t.Jar.Restore(st.Cookies, time.Now())
	t.mu.Lock()
	defer t.mu.Unlock()
	if st.CurrentURL != "" {
		if u, err := url.Parse(st.CurrentURL); err == nil {
			t.CurrentURL = u
		}
	}
	t.ReferrerPolicy = st.ReferrerPolicy
	t.History = append([]string(nil), st.History...)
	t.HistoryIdx = st.HistoryIdx
	if st.LocalStorage != nil {
		t.LocalStorage = make(map[string]map[string]string, len(st.LocalStorage))
		for k, v := range st.LocalStorage {
			t.LocalStorage[k] = copyStringMap(v)
		}
	}
	if st.SessionStorage != nil {
		t.SessionStorage = make(map[string]map[string]string, len(st.SessionStorage))
		for k, v := range st.SessionStorage {
			t.SessionStorage[k] = copyStringMap(v)
		}
	}
	return nil
}

func (t *Tab) SetLocalStorageItem(origin, key, value string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.LocalStorage[origin] == nil {
		t.LocalStorage[origin] = make(map[string]string)
	}
	t.LocalStorage[origin][key] = value
}

func isRedirectStatus(code int) bool {
	return code == 301 || code == 302 || code == 303 || code == 307 || code == 308
}

func isSameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

func headersToMap(hdrs []wire.OrderedHeader) map[string]string {
	m := make(map[string]string, len(hdrs))
	for _, h := range hdrs {
		k := strings.ToLower(h.Name)
		if existing, ok := m[k]; ok && existing != "" {
			m[k] = existing + ", " + h.Value
		} else {
			m[k] = h.Value
		}
	}
	return m
}

func copyStringMap(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func deleteCaseInsensitive(m map[string]string, key string) {
	for k := range m {
		if strings.EqualFold(k, key) {
			delete(m, k)
		}
	}
}

func looksHTML(ct string, body []byte) bool {
	lct := strings.ToLower(ct)
	if strings.Contains(lct, "html") || strings.Contains(lct, "xhtml") {
		return true
	}
	if lct != "" {
		return false
	}
	trim := strings.ToLower(strings.TrimSpace(string(body[:minInt(len(body), 128)])))
	return strings.HasPrefix(trim, "<!doctype") || strings.HasPrefix(trim, "<html")
}

func looksJSON(ct string, body []byte) bool {
	lct := strings.ToLower(ct)
	if strings.Contains(lct, "json") {
		return true
	}
	trim := strings.TrimSpace(string(body[:minInt(len(body), 32)]))
	return strings.HasPrefix(trim, "{") || strings.HasPrefix(trim, "[")
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
