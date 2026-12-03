package wire

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	http "github.com/bogdanfinn/fhttp"

	"mirage/internal/cookies"
	"mirage/internal/profiles"
)

type RequestRole string

const (
	RoleNavigate    RequestRole = "navigate"
	RoleFetch       RequestRole = "fetch"
	RoleForm        RequestRole = "form"
	RoleSubresource RequestRole = "subresource"
)

type HeaderSpec struct {
	Method         string
	TargetURL      *url.URL
	InitiatorURL   *url.URL
	Role           RequestRole
	ReferrerPolicy string
	CookieHeader   string
	ContentType    string
	ContentLength  int64
	ExtraHeaders   map[string]string
	SubresourceAs  string // script | style | image | font | empty
}

func ComputeSecFetchSite(initiator, target *url.URL) string {
	if initiator == nil || target == nil {
		return "none"
	}
	if strings.EqualFold(initiator.Scheme, target.Scheme) && strings.EqualFold(initiator.Host, target.Host) {
		return "same-origin"
	}
	if cookies.IsSameSite(initiator, target) {
		return "same-site"
	}
	return "cross-site"
}

func ComputeReferer(initiator, target *url.URL, policy string) string {
	if initiator == nil || target == nil {
		return ""
	}
	initScheme := strings.ToLower(initiator.Scheme)
	targetScheme := strings.ToLower(target.Scheme)
	if initScheme != "http" && initScheme != "https" {
		return ""
	}
	pol := strings.ToLower(strings.TrimSpace(policy))
	if pol == "" {
		pol = "strict-origin-when-cross-origin"
	}
	sameOrigin := initScheme == targetScheme && strings.EqualFold(initiator.Host, target.Host)
	originOnly := fmt.Sprintf("%s://%s/", initScheme, initiator.Host)
	fullNoFrag := func() string {
		copyU := *initiator
		copyU.Fragment = ""
		copyU.User = nil
		if copyU.Path == "" {
			copyU.Path = "/"
		}
		return copyU.String()
	}()

	switch pol {
	case "no-referrer":
		return ""
	case "no-referrer-when-downgrade":
		if initScheme == "https" && targetScheme == "http" {
			return ""
		}
		return fullNoFrag
	case "origin":
		return originOnly
	case "origin-when-cross-origin":
		if sameOrigin {
			return fullNoFrag
		}
		return originOnly
	case "same-origin":
		if sameOrigin {
			return fullNoFrag
		}
		return ""
	case "strict-origin":
		if initScheme == "https" && targetScheme == "http" {
			return ""
		}
		return originOnly
	case "unsafe-url":
		return fullNoFrag
	default: // strict-origin-when-cross-origin
		if initScheme == "https" && targetScheme == "http" {
			return ""
		}
		if sameOrigin {
			return fullNoFrag
		}
		return originOnly
	}
}

func BuildHeaders(p profiles.BrowserProfile, spec HeaderSpec) (http.Header, []string) {
	h := make(http.Header)
	method := strings.ToUpper(strings.TrimSpace(spec.Method))
	if method == "" {
		method = "GET"
	}
	role := spec.Role
	if role == "" {
		role = RoleNavigate
	}

	secFetchSite := ComputeSecFetchSite(spec.InitiatorURL, spec.TargetURL)
	referer := ComputeReferer(spec.InitiatorURL, spec.TargetURL, spec.ReferrerPolicy)

	if p.SendsClientHints {
		if p.SecCHUA != "" {
			h.Set("sec-ch-ua", p.SecCHUA)
		}
		if p.SecCHUAMobile != "" {
			h.Set("sec-ch-ua-mobile", p.SecCHUAMobile)
		}
		if p.SecCHUAPlatform != "" {
			h.Set("sec-ch-ua-platform", p.SecCHUAPlatform)
		}
	}

	h.Set("user-agent", p.UserAgent)
	h.Set("accept-encoding", p.AcceptEncoding)
	h.Set("accept-language", p.AcceptLanguage)

	switch role {
	case RoleNavigate, RoleForm:
		h.Set("accept", p.AcceptDocument)
		h.Set("upgrade-insecure-requests", "1")
		h.Set("sec-fetch-site", secFetchSite)
		h.Set("sec-fetch-mode", "navigate")
		h.Set("sec-fetch-user", "?1")
		h.Set("sec-fetch-dest", "document")
		if p.NavPriority != "" {
			h.Set("priority", p.NavPriority)
		}
		if role == RoleForm && spec.InitiatorURL != nil {
			h.Set("origin", fmt.Sprintf("%s://%s", strings.ToLower(spec.InitiatorURL.Scheme), spec.InitiatorURL.Host))
			h.Set("cache-control", "max-age=0")
		}
	case RoleFetch:
		h.Set("accept", p.AcceptAPI)
		h.Set("sec-fetch-site", secFetchSite)
		h.Set("sec-fetch-mode", "cors")
		dest := "empty"
		if spec.SubresourceAs != "" {
			dest = spec.SubresourceAs
		}
		h.Set("sec-fetch-dest", dest)
		if p.FetchPriority != "" {
			h.Set("priority", p.FetchPriority)
		}
		if spec.InitiatorURL != nil && (method == "POST" || method == "PUT" || method == "PATCH" || method == "DELETE" || secFetchSite != "same-origin") {
			h.Set("origin", fmt.Sprintf("%s://%s", strings.ToLower(spec.InitiatorURL.Scheme), spec.InitiatorURL.Host))
		}
	case RoleSubresource:
		dest := strings.TrimSpace(spec.SubresourceAs)
		if dest == "" {
			dest = "empty"
		}
		switch dest {
		case "style":
			h.Set("accept", "text/css,*/*;q=0.1")
		case "image":
			h.Set("accept", "image/avif,image/webp,image/apng,image/svg+xml,image/*,*/*;q=0.8")
		default:
			h.Set("accept", "*/*")
		}
		h.Set("sec-fetch-site", secFetchSite)
		h.Set("sec-fetch-mode", "no-cors")
		h.Set("sec-fetch-dest", dest)
		if p.FetchPriority != "" {
			h.Set("priority", p.FetchPriority)
		}
	}

	if referer != "" {
		h.Set("referer", referer)
	}
	if spec.ContentType != "" {
		h.Set("content-type", spec.ContentType)
	}
	if spec.ContentLength > 0 || (method == "POST" || method == "PUT" || method == "PATCH") {
		h.Set("content-length", strconv.FormatInt(spec.ContentLength, 10))
	}
	if spec.CookieHeader != "" {
		h.Set("cookie", spec.CookieHeader)
	}
	if p.HTTP2.SendTETrailers {
		h.Set("te", "trailers")
	}

	var customKeys []string
	for k, v := range spec.ExtraHeaders {
		kl := strings.ToLower(strings.TrimSpace(k))
		if kl == "" || strings.HasPrefix(kl, ":") || kl == "host" {
			continue
		}
		if h.Get(kl) == "" {
			customKeys = append(customKeys, kl)
		}
		h.Set(kl, v)
	}

	baseOrder := p.NavHeaderOrder
	if role == RoleFetch || role == RoleSubresource {
		baseOrder = p.FetchHeaderOrder
	}

	order := make([]string, 0, len(baseOrder)+len(customKeys))
	seen := make(map[string]bool, len(baseOrder)+len(customKeys))
	for _, k := range baseOrder {
		if len(h.Values(k)) > 0 && !seen[k] {
			seen[k] = true
			order = append(order, k)
		}
	}
	for _, k := range customKeys {
		if !seen[k] {
			seen[k] = true
			order = append(order, k)
		}
	}

	pOrder := append([]string(nil), p.HTTP2.PseudoOrder...)
	if len(pOrder) > 0 {
		h[http.PHeaderOrderKey] = pOrder
	}
	h[http.HeaderOrderKey] = order
	return h, order
}
