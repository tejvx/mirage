package dom

import (
	"bytes"
	"encoding/json"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/andybalholm/cascadia"
	xhtml "golang.org/x/net/html"
)

type MetaEntry struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

type FormField struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Value       string `json:"value"`
	Placeholder string `json:"placeholder,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

type FormInfo struct {
	Index   int         `json:"index"`
	ID      string      `json:"id,omitempty"`
	Name    string      `json:"name,omitempty"`
	Action  string      `json:"action"`
	Method  string      `json:"method"`
	Enctype string      `json:"enctype,omitempty"`
	Fields  []FormField `json:"fields"`
}

type LinkInfo struct {
	Index int    `json:"index"`
	Text  string `json:"text"`
	URL   string `json:"url"`
	Rel   string `json:"rel,omitempty"`
}

type SelectorMatch struct {
	Index      int               `json:"index"`
	Tag        string            `json:"tag"`
	Text       string            `json:"text"`
	HTML       string            `json:"html"`
	Attributes map[string]string `json:"attributes,omitempty"`
}

type PageSignals struct {
	ChallengeDetected bool     `json:"challenge_detected"`
	Provider          string   `json:"provider,omitempty"`
	Signals           []string `json:"signals,omitempty"`
}

type Document struct {
	Title               string            `json:"title"`
	Description         string            `json:"description,omitempty"`
	CanonicalURL        string            `json:"canonical_url,omitempty"`
	BaseURL             string            `json:"base_url,omitempty"`
	MetaReferrer        string            `json:"meta_referrer,omitempty"`
	MetaRefreshURL      string            `json:"meta_refresh_url,omitempty"`
	MetaRefreshDelay    int               `json:"meta_refresh_delay,omitempty"`
	OpenGraph           map[string]string `json:"open_graph,omitempty"`
	JSONLD              []string          `json:"json_ld,omitempty"`
	NextData            string            `json:"next_data,omitempty"`
	HydrationSnippets   []string          `json:"hydration_snippets,omitempty"`
	DiscoveredEndpoints []string          `json:"discovered_endpoints,omitempty"`
	Headings            []string          `json:"headings,omitempty"`
	Links               []LinkInfo        `json:"links,omitempty"`
	Forms               []FormInfo        `json:"forms,omitempty"`
	Scripts             []string          `json:"scripts,omitempty"`
	Stylesheets         []string          `json:"stylesheets,omitempty"`
	Images              []string          `json:"images,omitempty"`
	Markdown            string            `json:"markdown"`
	TextContent         string            `json:"text_content"`
	SanitizedHTML       string            `json:"sanitized_html"`
}

var (
	metaRefreshRe   = regexp.MustCompile(`(?i)^\s*(\d+)\s*(?:;\s*url\s*=\s*['"]?([^'"]+)['"]?)?`)
	nextFPushRe     = regexp.MustCompile(`self\.__next_f\.push\(\[1,"((?:\\.|[^"])*)"\]\)`)
	endpointRe      = regexp.MustCompile(`["']((?:https?://[^"'\s<>]+|/(?:api|graphql|v\d+)/[a-zA-Z0-9_./?&=-]+))["']`)
	spaceCollapseRe = regexp.MustCompile(`[ \t\r\n]+`)
)

func attrVal(n *xhtml.Node, key string) (string, bool) {
	kl := strings.ToLower(key)
	for _, a := range n.Attr {
		if strings.ToLower(a.Key) == kl {
			return a.Val, true
		}
	}
	return "", false
}

func resolveRef(base *url.URL, raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(strings.ToLower(s), "javascript:") || strings.HasPrefix(strings.ToLower(s), "vbscript:") {
		return ""
	}
	if base == nil {
		return s
	}
	ref, err := url.Parse(s)
	if err != nil {
		return s
	}
	return base.ResolveReference(ref).String()
}

func nodeText(n *xhtml.Node) string {
	var sb strings.Builder
	var walk func(*xhtml.Node)
	walk = func(cur *xhtml.Node) {
		if cur.Type == xhtml.ElementNode {
			switch strings.ToLower(cur.Data) {
			case "script", "style", "noscript":
				return
			}
		}
		if cur.Type == xhtml.TextNode {
			sb.WriteString(cur.Data)
			sb.WriteByte(' ')
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.TrimSpace(spaceCollapseRe.ReplaceAllString(sb.String(), " "))
}

func Inspect(pageURL *url.URL, rawBytes []byte) Document {
	doc := Document{
		OpenGraph: make(map[string]string),
	}
	root, err := xhtml.Parse(bytes.NewReader(rawBytes))
	if err != nil || root == nil {
		doc.TextContent = string(rawBytes)
		doc.Markdown = string(rawBytes)
		return doc
	}

	effectiveBase := pageURL
	// Pass 1: find <base href> first so subsequent links/forms resolve identically to Chrome
	var findBase func(*xhtml.Node)
	findBase = func(n *xhtml.Node) {
		if effectiveBase == nil || n == nil {
			return
		}
		if n.Type == xhtml.ElementNode && strings.EqualFold(n.Data, "base") {
			if href, ok := attrVal(n, "href"); ok && strings.TrimSpace(href) != "" {
				if parsed, err := url.Parse(strings.TrimSpace(href)); err == nil {
					effectiveBase = pageURL.ResolveReference(parsed)
					doc.BaseURL = effectiveBase.String()
					return
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			findBase(c)
			if doc.BaseURL != "" {
				return
			}
		}
	}
	findBase(root)
	if doc.BaseURL == "" && effectiveBase != nil {
		doc.BaseURL = effectiveBase.String()
	}

	seenScripts := map[string]bool{}
	seenStyles := map[string]bool{}
	seenImages := map[string]bool{}
	seenEndpoints := map[string]bool{}
	addEndpoint := func(ep string) {
		if len(ep) > 3 && len(doc.DiscoveredEndpoints) < 40 && !seenEndpoints[ep] {
			seenEndpoints[ep] = true
			doc.DiscoveredEndpoints = append(doc.DiscoveredEndpoints, ep)
		}
	}

	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n.Type == xhtml.ElementNode {
			tag := strings.ToLower(n.Data)
			switch tag {
			case "title":
				if doc.Title == "" {
					doc.Title = nodeText(n)
				}
			case "meta":
				name, _ := attrVal(n, "name")
				prop, _ := attrVal(n, "property")
				httpEq, _ := attrVal(n, "http-equiv")
				content, _ := attrVal(n, "content")
				nl := strings.ToLower(strings.TrimSpace(name))
				pl := strings.ToLower(strings.TrimSpace(prop))
				hl := strings.ToLower(strings.TrimSpace(httpEq))
				switch nl {
				case "description":
					if doc.Description == "" {
						doc.Description = content
					}
				case "referrer":
					doc.MetaReferrer = strings.TrimSpace(content)
				}
				if strings.HasPrefix(pl, "og:") || strings.HasPrefix(nl, "twitter:") {
					key := pl
					if key == "" {
						key = nl
					}
					doc.OpenGraph[key] = content
				}
				if hl == "refresh" && content != "" && doc.MetaRefreshURL == "" {
					if m := metaRefreshRe.FindStringSubmatch(content); len(m) > 0 {
						delay, _ := strconv.Atoi(m[1])
						doc.MetaRefreshDelay = delay
						if len(m) > 2 && m[2] != "" {
							doc.MetaRefreshURL = resolveRef(effectiveBase, m[2])
						}
					}
				}
			case "link":
				rel, _ := attrVal(n, "rel")
				href, _ := attrVal(n, "href")
				rl := strings.ToLower(rel)
				abs := resolveRef(effectiveBase, href)
				if abs != "" {
					if strings.Contains(rl, "canonical") && doc.CanonicalURL == "" {
						doc.CanonicalURL = abs
					}
					if strings.Contains(rl, "stylesheet") && !seenStyles[abs] && len(doc.Stylesheets) < 40 {
						seenStyles[abs] = true
						doc.Stylesheets = append(doc.Stylesheets, abs)
					}
				}
			case "h1", "h2", "h3":
				txt := nodeText(n)
				if txt != "" && len(doc.Headings) < 40 {
					doc.Headings = append(doc.Headings, txt)
				}
			case "a":
				if href, ok := attrVal(n, "href"); ok {
					abs := resolveRef(effectiveBase, href)
					if abs != "" && len(doc.Links) < 250 {
						rel, _ := attrVal(n, "rel")
						doc.Links = append(doc.Links, LinkInfo{
							Index: len(doc.Links),
							Text:  nodeText(n),
							URL:   abs,
							Rel:   rel,
						})
					}
				}
			case "img":
				if src, ok := attrVal(n, "src"); ok {
					abs := resolveRef(effectiveBase, src)
					if abs != "" && !seenImages[abs] && len(doc.Images) < 100 {
						seenImages[abs] = true
						doc.Images = append(doc.Images, abs)
					}
				}
			case "script":
				idVal, _ := attrVal(n, "id")
				typVal, _ := attrVal(n, "type")
				srcVal, hasSrc := attrVal(n, "src")
				if hasSrc {
					if abs := resolveRef(effectiveBase, srcVal); abs != "" && !seenScripts[abs] && len(doc.Scripts) < 60 {
						seenScripts[abs] = true
						doc.Scripts = append(doc.Scripts, abs)
					}
				}
				var sb strings.Builder
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					if c.Type == xhtml.TextNode {
						sb.WriteString(c.Data)
					}
				}
				rawScript := strings.TrimSpace(sb.String())
				if rawScript != "" {
					tl := strings.ToLower(typVal)
					switch {
					case strings.Contains(tl, "ld+json"):
						if json.Valid([]byte(rawScript)) && len(doc.JSONLD) < 20 {
							doc.JSONLD = append(doc.JSONLD, rawScript)
						}
					case idVal == "__NEXT_DATA__":
						doc.NextData = rawScript
					case idVal == "__NUXT_DATA__" || strings.Contains(rawScript, "window.__INITIAL_STATE__") || strings.Contains(rawScript, "window.__remixContext"):
						if len(doc.HydrationSnippets) < 20 {
							snip := rawScript
							if len(snip) > 4000 {
								snip = snip[:4000]
							}
							doc.HydrationSnippets = append(doc.HydrationSnippets, snip)
						}
					}
					for _, mm := range nextFPushRe.FindAllStringSubmatch(rawScript, 15) {
						if len(mm) > 1 && len(doc.HydrationSnippets) < 20 {
							unescaped := mm[1]
							if len(unescaped) > 2000 {
								unescaped = unescaped[:2000]
							}
							doc.HydrationSnippets = append(doc.HydrationSnippets, unescaped)
						}
					}
					for _, em := range endpointRe.FindAllStringSubmatch(rawScript, 25) {
						if len(em) > 1 {
							addEndpoint(em[1])
						}
					}
				}
			case "form":
				if len(doc.Forms) < 40 {
					doc.Forms = append(doc.Forms, parseForm(n, len(doc.Forms), effectiveBase))
				}
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)

	doc.TextContent = nodeText(root)
	doc.Markdown = RenderMarkdown(root, effectiveBase)
	doc.SanitizedHTML = RenderSanitizedPreview(root, effectiveBase)
	return doc
}

func parseForm(formNode *xhtml.Node, idx int, base *url.URL) FormInfo {
	idVal, _ := attrVal(formNode, "id")
	nameVal, _ := attrVal(formNode, "name")
	actionRaw, _ := attrVal(formNode, "action")
	methodRaw, _ := attrVal(formNode, "method")
	enctypeVal, _ := attrVal(formNode, "enctype")

	action := ""
	if actionRaw == "" && base != nil {
		action = base.String()
	} else {
		action = resolveRef(base, actionRaw)
	}
	method := strings.ToUpper(strings.TrimSpace(methodRaw))
	if method == "" {
		method = "GET"
	}
	fi := FormInfo{
		Index:   idx,
		ID:      idVal,
		Name:    nameVal,
		Action:  action,
		Method:  method,
		Enctype: enctypeVal,
	}

	var walkFields func(*xhtml.Node)
	walkFields = func(n *xhtml.Node) {
		if n.Type == xhtml.ElementNode {
			switch strings.ToLower(n.Data) {
			case "input":
				fname, _ := attrVal(n, "name")
				if fname == "" {
					break
				}
				ftype, _ := attrVal(n, "type")
				ftype = strings.ToLower(strings.TrimSpace(ftype))
				if ftype == "" {
					ftype = "text"
				}
				_, disabled := attrVal(n, "disabled")
				if disabled {
					break
				}
				if (ftype == "checkbox" || ftype == "radio") && func() bool { _, ok := attrVal(n, "checked"); return !ok }() {
					break
				}
				fval, _ := attrVal(n, "value")
				ph, _ := attrVal(n, "placeholder")
				_, req := attrVal(n, "required")
				fi.Fields = append(fi.Fields, FormField{
					Name:        fname,
					Type:        ftype,
					Value:       fval,
					Placeholder: ph,
					Required:    req,
				})
			case "textarea":
				fname, _ := attrVal(n, "name")
				if fname != "" {
					_, req := attrVal(n, "required")
					fi.Fields = append(fi.Fields, FormField{
						Name:     fname,
						Type:     "textarea",
						Value:    nodeText(n),
						Required: req,
					})
				}
			case "select":
				fname, _ := attrVal(n, "name")
				if fname != "" {
					val := selectDefaultValue(n)
					fi.Fields = append(fi.Fields, FormField{
						Name:  fname,
						Type:  "select",
						Value: val,
					})
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walkFields(c)
		}
	}
	walkFields(formNode)
	return fi
}

func selectDefaultValue(selNode *xhtml.Node) string {
	var firstVal string
	var walkOpts func(*xhtml.Node) string
	walkOpts = func(n *xhtml.Node) string {
		if n.Type == xhtml.ElementNode && strings.EqualFold(n.Data, "option") {
			v, hasVal := attrVal(n, "value")
			if !hasVal {
				v = nodeText(n)
			}
			if firstVal == "" {
				firstVal = v
			}
			if _, ok := attrVal(n, "selected"); ok {
				return v
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if found := walkOpts(c); found != "" {
				return found
			}
		}
		return ""
	}
	if sel := walkOpts(selNode); sel != "" {
		return sel
	}
	return firstVal
}

func QuerySelector(rawBytes []byte, base *url.URL, selector string) []SelectorMatch {
	sel, err := cascadia.Compile(strings.TrimSpace(selector))
	if err != nil {
		return nil
	}
	root, err := xhtml.Parse(bytes.NewReader(rawBytes))
	if err != nil || root == nil {
		return nil
	}
	nodes := cascadia.QueryAll(root, sel)
	out := make([]SelectorMatch, 0, len(nodes))
	for i, n := range nodes {
		if i >= 100 {
			break
		}
		attrs := make(map[string]string, len(n.Attr))
		for _, a := range n.Attr {
			v := a.Val
			if (a.Key == "href" || a.Key == "src" || a.Key == "action") && base != nil {
				if resolved := resolveRef(base, v); resolved != "" {
					v = resolved
				}
			}
			attrs[a.Key] = v
		}
		var htmlBuf bytes.Buffer
		_ = xhtml.Render(&htmlBuf, n)
		out = append(out, SelectorMatch{
			Index:      i,
			Tag:        strings.ToLower(n.Data),
			Text:       nodeText(n),
			HTML:       htmlBuf.String(),
			Attributes: attrs,
		})
	}
	return out
}

func RenderMarkdown(root *xhtml.Node, base *url.URL) string {
	var sb strings.Builder
	var walk func(*xhtml.Node, bool)
	walk = func(n *xhtml.Node, inPre bool) {
		switch n.Type {
		case xhtml.TextNode:
			txt := n.Data
			if !inPre {
				txt = spaceCollapseRe.ReplaceAllString(txt, " ")
				if strings.TrimSpace(txt) == "" {
					return
				}
			}
			sb.WriteString(txt)
			return
		case xhtml.ElementNode:
			tag := strings.ToLower(n.Data)
			switch tag {
			case "script", "style", "noscript", "svg", "template", "head":
				return
			case "h1", "h2", "h3", "h4":
				lvl := int(tag[1] - '0')
				sb.WriteString("\n" + strings.Repeat("#", lvl) + " ")
				sb.WriteString(nodeText(n))
				sb.WriteString("\n\n")
				return
			case "p", "div", "section", "article", "blockquote":
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					walk(c, inPre)
				}
				sb.WriteString("\n\n")
				return
			case "br":
				sb.WriteString("\n")
				return
			case "li":
				sb.WriteString("\n- ")
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					walk(c, inPre)
				}
				return
			case "pre":
				sb.WriteString("\n```\n")
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					walk(c, true)
				}
				sb.WriteString("\n```\n\n")
				return
			case "code":
				if !inPre {
					sb.WriteByte('`')
					sb.WriteString(nodeText(n))
					sb.WriteByte('`')
					return
				}
			case "a":
				href, ok := attrVal(n, "href")
				label := nodeText(n)
				if ok {
					abs := resolveRef(base, href)
					if abs != "" && label != "" {
						sb.WriteString("[" + label + "](" + abs + ") ")
						return
					}
				}
			case "img":
				alt, _ := attrVal(n, "alt")
				src, _ := attrVal(n, "src")
				if abs := resolveRef(base, src); abs != "" {
					sb.WriteString("![" + alt + "](" + abs + ")\n")
				}
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inPre)
		}
	}
	walk(root, false)
	lines := strings.Split(sb.String(), "\n")
	var clean []string
	blankStreak := 0
	for _, line := range lines {
		tr := strings.TrimSpace(line)
		if tr == "" {
			blankStreak++
			if blankStreak <= 1 {
				clean = append(clean, "")
			}
		} else {
			blankStreak = 0
			clean = append(clean, tr)
		}
	}
	return strings.TrimSpace(strings.Join(clean, "\n"))
}

func RenderSanitizedPreview(root *xhtml.Node, base *url.URL) string {
	var sb strings.Builder
	var writeNode func(*xhtml.Node)
	writeNode = func(n *xhtml.Node) {
		switch n.Type {
		case xhtml.DocumentNode:
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				writeNode(c)
			}
		case xhtml.DoctypeNode:
			sb.WriteString("<!doctype html>\n")
		case xhtml.TextNode:
			sb.WriteString(html.EscapeString(n.Data))
		case xhtml.ElementNode:
			tag := strings.ToLower(n.Data)
			if tag == "script" || tag == "noscript" || tag == "iframe" || tag == "object" || tag == "embed" || tag == "base" {
				return
			}
			if tag == "meta" {
				if he, ok := attrVal(n, "http-equiv"); ok && strings.EqualFold(strings.TrimSpace(he), "refresh") {
					return
				}
			}
			sb.WriteByte('<')
			sb.WriteString(tag)
			for _, a := range n.Attr {
				kl := strings.ToLower(a.Key)
				if strings.HasPrefix(kl, "on") || kl == "srcdoc" {
					continue
				}
				val := a.Val
				if kl == "href" || kl == "src" || kl == "action" {
					lowerV := strings.ToLower(strings.TrimSpace(val))
					if strings.HasPrefix(lowerV, "javascript:") || strings.HasPrefix(lowerV, "vbscript:") || strings.HasPrefix(lowerV, "data:text/html") {
						val = "#"
					} else if abs := resolveRef(base, val); abs != "" {
						val = abs
					}
				}
				sb.WriteByte(' ')
				sb.WriteString(kl)
				sb.WriteString(`="`)
				sb.WriteString(html.EscapeString(val))
				sb.WriteByte('"')
			}
			sb.WriteByte('>')
			if tag == "area" || tag == "br" || tag == "col" || tag == "embed" || tag == "hr" || tag == "img" || tag == "input" || tag == "link" || tag == "meta" || tag == "source" || tag == "track" || tag == "wbr" {
				return
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				writeNode(c)
			}
			sb.WriteString("</")
			sb.WriteString(tag)
			sb.WriteByte('>')
		}
	}
	writeNode(root)
	return sb.String()
}

func DetectSignals(status int, respHeaders map[string]string, body []byte) PageSignals {
	var sig PageSignals
	add := func(s string) {
		sig.Signals = append(sig.Signals, s)
	}
	lowBody := strings.ToLower(string(body))
	if len(lowBody) > 65536 {
		lowBody = lowBody[:65536]
	}

	lowHdrs := make(map[string]string, len(respHeaders))
	for k, v := range respHeaders {
		lowHdrs[strings.ToLower(k)] = strings.ToLower(v)
	}

	if lowHdrs["cf-mitigated"] == "challenge" || strings.Contains(lowBody, "just a moment...") || strings.Contains(lowBody, "cf-turnstile") || strings.Contains(lowBody, "/cdn-cgi/challenge-platform") {
		sig.ChallengeDetected = true
		sig.Provider = "Cloudflare"
		add("Cloudflare challenge/verification gate detected")
	}
	if strings.Contains(lowHdrs["server"], "datadome") || strings.Contains(lowBody, "captcha-delivery.com") {
		sig.ChallengeDetected = true
		if sig.Provider == "" {
			sig.Provider = "DataDome"
		}
		add("DataDome challenge detected")
	}
	if strings.Contains(lowBody, "_pxcaptcha") || strings.Contains(lowBody, "perimeterx") {
		sig.ChallengeDetected = true
		if sig.Provider == "" {
			sig.Provider = "PerimeterX / HUMAN"
		}
		add("PerimeterX check detected")
	}
	if strings.Contains(lowHdrs["x-akamai-transformed"], "1") || strings.Contains(lowBody, "ak_bmsc") {
		add("Akamai Bot Manager cookie/edge header observed")
	}
	if status == 429 || lowHdrs["retry-after"] != "" {
		add("Rate limit signaled (HTTP 429 / Retry-After)")
	}
	if status == 401 || status == 403 {
		add("Access restricted (HTTP " + strconv.Itoa(status) + ")")
	}
	return sig
}
