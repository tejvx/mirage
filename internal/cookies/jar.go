package cookies

import (
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"
)

type SameSite int

const (
	SameSiteDefault SameSite = iota
	SameSiteLax
	SameSiteStrict
	SameSiteNone
)

func (s SameSite) String() string {
	switch s {
	case SameSiteLax:
		return "Lax"
	case SameSiteStrict:
		return "Strict"
	case SameSiteNone:
		return "None"
	default:
		return "Default"
	}
}

type StoredCookie struct {
	Name       string   `json:"name"`
	Value      string   `json:"value"`
	Domain     string   `json:"domain"`
	Path       string   `json:"path"`
	Expires    int64    `json:"expires_unix"`
	Persistent bool     `json:"persistent"`
	HostOnly   bool     `json:"host_only"`
	Secure     bool     `json:"secure"`
	HTTPOnly   bool     `json:"http_only"`
	SameSite   SameSite `json:"same_site"`
	CreatedAt  int64    `json:"created_at_unix"`
}

type RequestContext struct {
	IsTopLevelNav bool
	Method        string
	SiteOrigin    *url.URL
}

type Jar struct {
	mu      sync.RWMutex
	cookies map[string]StoredCookie
}

func NewJar() *Jar {
	return &Jar{cookies: make(map[string]StoredCookie)}
}

func cookieKey(domain, path, name string) string {
	return strings.ToLower(domain) + "\x00" + path + "\x00" + name
}

func DefaultPath(reqPath string) string {
	if reqPath == "" || !strings.HasPrefix(reqPath, "/") {
		return "/"
	}
	if reqPath == "/" {
		return "/"
	}
	idx := strings.LastIndex(reqPath, "/")
	if idx <= 0 {
		return "/"
	}
	return reqPath[:idx]
}

func CanonicalHost(u *url.URL) string {
	if u == nil {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

func IsSameSite(a, b *url.URL) bool {
	if a == nil || b == nil {
		return true
	}
	ha := CanonicalHost(a)
	hb := CanonicalHost(b)
	if ha == "" || hb == "" {
		return true
	}
	if !strings.EqualFold(a.Scheme, b.Scheme) {
		return false
	}
	if ha == hb {
		return true
	}
	ra, errA := publicsuffix.EffectiveTLDPlusOne(ha)
	rb, errB := publicsuffix.EffectiveTLDPlusOne(hb)
	if errA == nil && errB == nil && ra == rb {
		return true
	}
	return false
}

func domainMatch(host, cookieDomain string, hostOnly bool) bool {
	if hostOnly {
		return host == cookieDomain
	}
	if host == cookieDomain {
		return true
	}
	if net.ParseIP(host) != nil {
		return false
	}
	return strings.HasSuffix(host, "."+cookieDomain)
}

func pathMatch(reqPath, cookiePath string) bool {
	if reqPath == "" {
		reqPath = "/"
	}
	if reqPath == cookiePath {
		return true
	}
	if strings.HasPrefix(reqPath, cookiePath) {
		if strings.HasSuffix(cookiePath, "/") {
			return true
		}
		if len(reqPath) > len(cookiePath) && reqPath[len(cookiePath)] == '/' {
			return true
		}
	}
	return false
}

var cookieDateLayouts = []string{
	time.RFC1123,
	time.RFC1123Z,
	"Mon, 02-Jan-2006 15:04:05 MST",
	"Mon, 2-Jan-2006 15:04:05 MST",
	time.RFC850,
	time.ANSIC,
}

func parseCookieDate(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	for _, layout := range cookieDateLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func isPublicSuffixDomain(dom string) bool {
	if net.ParseIP(dom) != nil {
		return false
	}
	ps, icann := publicsuffix.PublicSuffix(dom)
	if ps == dom && icann {
		return true
	}
	if _, err := publicsuffix.EffectiveTLDPlusOne(dom); err != nil {
		return true
	}
	return false
}

func (j *Jar) SetFromHeader(reqURL *url.URL, header string, now time.Time) {
	if reqURL == nil || strings.TrimSpace(header) == "" {
		return
	}
	parts := strings.Split(header, ";")
	nv := strings.TrimSpace(parts[0])
	eq := strings.IndexByte(nv, '=')
	if eq <= 0 {
		return
	}
	name := strings.TrimSpace(nv[:eq])
	val := strings.TrimSpace(nv[eq+1:])
	if name == "" || strings.ContainsAny(name, " \t\r\n") {
		return
	}

	reqHost := CanonicalHost(reqURL)
	if reqHost == "" {
		return
	}
	isHTTPS := strings.EqualFold(reqURL.Scheme, "https")

	c := StoredCookie{
		Name:      name,
		Value:     val,
		Domain:    reqHost,
		Path:      DefaultPath(reqURL.Path),
		HostOnly:  true,
		SameSite:  SameSiteLax,
		CreatedAt: now.UnixNano(),
	}

	var hasMaxAge bool
	var maxAgeSec int64
	var rawDomain string
	var explicitPath string

	for _, attr := range parts[1:] {
		a := strings.TrimSpace(attr)
		if a == "" {
			continue
		}
		k, v, hasVal := strings.Cut(a, "=")
		kl := strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		switch kl {
		case "domain":
			if !hasVal || v == "" {
				return
			}
			dom := strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(v), "."), ".")
			if dom == "" {
				return
			}
			rawDomain = dom
		case "path":
			if hasVal && strings.HasPrefix(v, "/") {
				explicitPath = v
			}
		case "secure":
			c.Secure = true
		case "httponly":
			c.HTTPOnly = true
		case "max-age":
			if hasVal {
				if sec, err := strconv.ParseInt(v, 10, 64); err == nil {
					hasMaxAge = true
					maxAgeSec = sec
				}
			}
		case "expires":
			if hasVal && !hasMaxAge {
				if exp, ok := parseCookieDate(v); ok {
					c.Persistent = true
					c.Expires = exp.Unix()
				}
			}
		case "samesite":
			switch strings.ToLower(v) {
			case "strict":
				c.SameSite = SameSiteStrict
			case "lax":
				c.SameSite = SameSiteLax
			case "none":
				c.SameSite = SameSiteNone
			}
		}
	}

	if explicitPath != "" {
		c.Path = explicitPath
	}

	if rawDomain != "" {
		if isPublicSuffixDomain(rawDomain) && rawDomain != reqHost {
			return
		}
		if !domainMatch(reqHost, rawDomain, false) {
			return
		}
		c.Domain = rawDomain
		c.HostOnly = false
	}

	// RFC 6265bis __Secure- & __Host- prefix enforcement
	if strings.HasPrefix(c.Name, "__Secure-") && (!c.Secure || !isHTTPS) {
		return
	}
	if strings.HasPrefix(c.Name, "__Host-") {
		if !c.Secure || !isHTTPS || !c.HostOnly || c.Path != "/" {
			return
		}
	}

	if c.SameSite == SameSiteNone && !c.Secure {
		return
	}

	if hasMaxAge {
		c.Persistent = true
		if maxAgeSec <= 0 {
			j.mu.Lock()
			delete(j.cookies, cookieKey(c.Domain, c.Path, c.Name))
			j.mu.Unlock()
			return
		}
		c.Expires = now.Add(time.Duration(maxAgeSec) * time.Second).Unix()
	} else if c.Persistent && c.Expires <= now.Unix() {
		j.mu.Lock()
		delete(j.cookies, cookieKey(c.Domain, c.Path, c.Name))
		j.mu.Unlock()
		return
	}

	j.mu.Lock()
	if existing, exists := j.cookies[cookieKey(c.Domain, c.Path, c.Name)]; exists {
		c.CreatedAt = existing.CreatedAt
	}
	j.cookies[cookieKey(c.Domain, c.Path, c.Name)] = c
	j.mu.Unlock()
}

func (j *Jar) HeaderValue(reqURL *url.URL, ctx RequestContext, now time.Time) string {
	matched := j.Match(reqURL, ctx, now)
	if len(matched) == 0 {
		return ""
	}
	parts := make([]string, 0, len(matched))
	for _, c := range matched {
		parts = append(parts, c.Name+"="+c.Value)
	}
	return strings.Join(parts, "; ")
}

func (j *Jar) Match(reqURL *url.URL, ctx RequestContext, now time.Time) []StoredCookie {
	if reqURL == nil {
		return nil
	}
	host := CanonicalHost(reqURL)
	if host == "" {
		return nil
	}
	reqPath := reqURL.Path
	if reqPath == "" {
		reqPath = "/"
	}
	isHTTPS := strings.EqualFold(reqURL.Scheme, "https")
	sameSite := IsSameSite(ctx.SiteOrigin, reqURL)
	method := strings.ToUpper(strings.TrimSpace(ctx.Method))
	safeMethod := method == "" || method == "GET" || method == "HEAD" || method == "OPTIONS"

	j.mu.Lock()
	defer j.mu.Unlock()

	nowUnix := now.Unix()
	var out []StoredCookie
	for key, c := range j.cookies {
		if c.Persistent && c.Expires <= nowUnix {
			delete(j.cookies, key)
			continue
		}
		if c.Secure && !isHTTPS {
			continue
		}
		if !domainMatch(host, c.Domain, c.HostOnly) {
			continue
		}
		if !pathMatch(reqPath, c.Path) {
			continue
		}
		if !sameSite {
			switch c.SameSite {
			case SameSiteStrict:
				continue
			case SameSiteLax, SameSiteDefault:
				if !(ctx.IsTopLevelNav && safeMethod) {
					continue
				}
			case SameSiteNone:
				if !c.Secure {
					continue
				}
			}
		}
		out = append(out, c)
	}

	sort.Slice(out, func(i, j int) bool {
		if len(out[i].Path) != len(out[j].Path) {
			return len(out[i].Path) > len(out[j].Path)
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

func (j *Jar) Export(now time.Time) []StoredCookie {
	j.mu.Lock()
	defer j.mu.Unlock()
	nowUnix := now.Unix()
	out := make([]StoredCookie, 0, len(j.cookies))
	for k, c := range j.cookies {
		if c.Persistent && c.Expires <= nowUnix {
			delete(j.cookies, k)
			continue
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Domain != out[j].Domain {
			return out[i].Domain < out[j].Domain
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (j *Jar) Restore(items []StoredCookie, now time.Time) {
	j.mu.Lock()
	defer j.mu.Unlock()
	nowUnix := now.Unix()
	for _, c := range items {
		if c.Persistent && c.Expires <= nowUnix {
			continue
		}
		j.cookies[cookieKey(c.Domain, c.Path, c.Name)] = c
	}
}

func (j *Jar) Clear() {
	j.mu.Lock()
	j.cookies = make(map[string]StoredCookie)
	j.mu.Unlock()
}

func (j *Jar) Delete(domain, path, name string) {
	j.mu.Lock()
	delete(j.cookies, cookieKey(domain, path, name))
	j.mu.Unlock()
}
