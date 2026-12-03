package profiles

import (
	"fmt"
	"sort"
	"strings"

	"github.com/bogdanfinn/fhttp/http2"
	utls "github.com/bogdanfinn/utls"
)

type Family string

const (
	FamilyChrome  Family = "chrome"
	FamilyFirefox Family = "firefox"
	FamilySafari  Family = "safari"
	FamilyEdge    Family = "edge"
)

type NavigatorInfo struct {
	Platform            string   `json:"platform"`
	Vendor              string   `json:"vendor"`
	Languages           []string `json:"languages"`
	HardwareConcurrency int      `json:"hardware_concurrency"`
	DeviceMemoryGB      int      `json:"device_memory_gb,omitempty"`
	MaxTouchPoints      int      `json:"max_touch_points"`
	ViewportWidth       int      `json:"viewport_width"`
	ViewportHeight      int      `json:"viewport_height"`
	DeviceScaleFactor   float64  `json:"device_scale_factor"`
	Mobile              bool     `json:"mobile"`
}

type HTTP2Spec struct {
	Settings       map[http2.SettingID]uint32
	SettingsOrder  []http2.SettingID
	ConnectionFlow uint32
	PseudoOrder    []string
	HeaderPriority *http2.PriorityParam
	StreamID       uint32
	SendTETrailers bool
}

type BrowserProfile struct {
	ID                      string        `json:"id"`
	Name                    string        `json:"name"`
	Family                  Family        `json:"family"`
	Version                 string        `json:"version"`
	OS                      string        `json:"os"`
	Mobile                  bool          `json:"mobile"`
	Description             string        `json:"description"`
	UserAgent               string        `json:"user_agent"`
	SecCHUA                 string        `json:"sec_ch_ua,omitempty"`
	SecCHUAMobile           string        `json:"sec_ch_ua_mobile,omitempty"`
	SecCHUAPlatform         string        `json:"sec_ch_ua_platform,omitempty"`
	SendsClientHints        bool          `json:"sends_client_hints"`
	AcceptDocument          string        `json:"accept_document"`
	AcceptAPI               string        `json:"accept_api"`
	AcceptEncoding          string        `json:"accept_encoding"`
	AcceptLanguage          string        `json:"accept_language"`
	NavPriority             string        `json:"nav_priority,omitempty"`
	FetchPriority           string        `json:"fetch_priority,omitempty"`
	Navigator               NavigatorInfo `json:"navigator"`
	ClientHello             utls.ClientHelloID
	RandomTLSExtensionOrder bool
	HTTP2                   HTTP2Spec `json:"-"`
	ExpectedJA4Prefix       string    `json:"expected_ja4_prefix"`
	NavHeaderOrder          []string  `json:"nav_header_order"`
	FetchHeaderOrder        []string  `json:"fetch_header_order"`
}

func (p BrowserProfile) AkamaiString() string {
	var settings []string
	for _, id := range p.HTTP2.SettingsOrder {
		if val, ok := p.HTTP2.Settings[id]; ok {
			settings = append(settings, fmt.Sprintf("%d:%d", uint16(id), val))
		}
	}
	var pShort []string
	for _, ph := range p.HTTP2.PseudoOrder {
		switch ph {
		case ":method":
			pShort = append(pShort, "m")
		case ":authority":
			pShort = append(pShort, "a")
		case ":scheme":
			pShort = append(pShort, "s")
		case ":path":
			pShort = append(pShort, "p")
		}
	}
	return fmt.Sprintf("%s|%d|0|%s", strings.Join(settings, ";"), p.HTTP2.ConnectionFlow, strings.Join(pShort, ","))
}

func chromeH2Spec() HTTP2Spec {
	return HTTP2Spec{
		Settings: map[http2.SettingID]uint32{
			http2.SettingHeaderTableSize:   65536,
			http2.SettingEnablePush:        0,
			http2.SettingInitialWindowSize: 6291456,
			http2.SettingMaxHeaderListSize: 262144,
		},
		SettingsOrder: []http2.SettingID{
			http2.SettingHeaderTableSize,
			http2.SettingEnablePush,
			http2.SettingInitialWindowSize,
			http2.SettingMaxHeaderListSize,
		},
		ConnectionFlow: 15663105,
		PseudoOrder:    []string{":method", ":authority", ":scheme", ":path"},
		HeaderPriority: &http2.PriorityParam{Weight: 255, StreamDep: 0, Exclusive: true},
	}
}

func firefoxH2Spec() HTTP2Spec {
	return HTTP2Spec{
		Settings: map[http2.SettingID]uint32{
			http2.SettingHeaderTableSize:   65536,
			http2.SettingEnablePush:        0,
			http2.SettingInitialWindowSize: 131072,
			http2.SettingMaxFrameSize:      16384,
		},
		SettingsOrder: []http2.SettingID{
			http2.SettingHeaderTableSize,
			http2.SettingEnablePush,
			http2.SettingInitialWindowSize,
			http2.SettingMaxFrameSize,
		},
		ConnectionFlow: 12517377,
		PseudoOrder:    []string{":method", ":path", ":authority", ":scheme"},
		SendTETrailers: true,
	}
}

func safariH2Spec() HTTP2Spec {
	return HTTP2Spec{
		Settings: map[http2.SettingID]uint32{
			http2.SettingEnablePush:           0,
			http2.SettingMaxConcurrentStreams: 100,
			http2.SettingInitialWindowSize:    2097152,
			http2.SettingNoRFC7540Priorities:  1,
		},
		SettingsOrder: []http2.SettingID{
			http2.SettingEnablePush,
			http2.SettingMaxConcurrentStreams,
			http2.SettingInitialWindowSize,
			http2.SettingNoRFC7540Priorities,
		},
		ConnectionFlow: 10420225,
		PseudoOrder:    []string{":method", ":scheme", ":path", ":authority"},
	}
}

var chromeNavOrder = []string{
	"content-length",
	"cache-control",
	"sec-ch-ua",
	"sec-ch-ua-mobile",
	"sec-ch-ua-platform",
	"origin",
	"content-type",
	"upgrade-insecure-requests",
	"user-agent",
	"accept",
	"sec-fetch-site",
	"sec-fetch-mode",
	"sec-fetch-user",
	"sec-fetch-dest",
	"referer",
	"accept-encoding",
	"accept-language",
	"cookie",
	"priority",
}

var chromeFetchOrder = []string{
	"content-length",
	"sec-ch-ua-platform",
	"user-agent",
	"sec-ch-ua",
	"content-type",
	"sec-ch-ua-mobile",
	"accept",
	"origin",
	"sec-fetch-site",
	"sec-fetch-mode",
	"sec-fetch-dest",
	"referer",
	"accept-encoding",
	"accept-language",
	"cookie",
	"priority",
}

var firefoxNavOrder = []string{
	"user-agent",
	"accept",
	"accept-language",
	"accept-encoding",
	"origin",
	"content-type",
	"content-length",
	"referer",
	"cookie",
	"upgrade-insecure-requests",
	"sec-fetch-dest",
	"sec-fetch-mode",
	"sec-fetch-site",
	"sec-fetch-user",
	"priority",
	"te",
}

var safariNavOrder = []string{
	"accept",
	"sec-fetch-site",
	"accept-encoding",
	"sec-fetch-mode",
	"user-agent",
	"accept-language",
	"referer",
	"sec-fetch-dest",
	"origin",
	"content-type",
	"content-length",
	"cookie",
	"priority",
}

var catalog = map[string]BrowserProfile{
	"chrome_155_win": {
		ID:                      "chrome_155_win",
		Name:                    "Chrome 155 (Windows 11)",
		Family:                  FamilyChrome,
		Version:                 "155.0.0.0",
		OS:                      "Windows 11",
		Description:             "Desktop Chromium BoringSSL TLS 1.3 (X25519MLKEM768 + ALPS + ECH + Brotli/Zstd) & HTTP/2 parity",
		UserAgent:               "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36",
		SecCHUA:                 `"Chromium";v="155", "Not.A/Brand";v="24", "Google Chrome";v="155"`,
		SecCHUAMobile:           "?0",
		SecCHUAPlatform:         `"Windows"`,
		SendsClientHints:        true,
		AcceptDocument:          "text/html,application/xhtml+xml,application/xml;q=0.9,image/jxl,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7",
		AcceptAPI:               "*/*",
		AcceptEncoding:          "gzip, deflate, br, zstd",
		AcceptLanguage:          "en-US,en;q=0.9",
		NavPriority:             "u=0, i",
		FetchPriority:           "u=1, i",
		ClientHello:             utls.HelloChrome_155,
		RandomTLSExtensionOrder: true,
		HTTP2:                   chromeH2Spec(),
		ExpectedJA4Prefix:       "t13d1517h2",
		NavHeaderOrder:          chromeNavOrder,
		FetchHeaderOrder:        chromeFetchOrder,
		Navigator: NavigatorInfo{
			Platform:            "Win32",
			Vendor:              "Google Inc.",
			Languages:           []string{"en-US", "en"},
			HardwareConcurrency: 8,
			DeviceMemoryGB:      8,
			ViewportWidth:       1440,
			ViewportHeight:      900,
			DeviceScaleFactor:   1,
		},
	},
	"chrome_155_mac": {
		ID:                      "chrome_155_mac",
		Name:                    "Chrome 155 (macOS)",
		Family:                  FamilyChrome,
		Version:                 "155.0.0.0",
		OS:                      "macOS Sequoia",
		Description:             "Desktop macOS Apple Silicon Chrome 155 BoringSSL + H2 persona",
		UserAgent:               "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36",
		SecCHUA:                 `"Chromium";v="155", "Not.A/Brand";v="24", "Google Chrome";v="155"`,
		SecCHUAMobile:           "?0",
		SecCHUAPlatform:         `"macOS"`,
		SendsClientHints:        true,
		AcceptDocument:          "text/html,application/xhtml+xml,application/xml;q=0.9,image/jxl,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7",
		AcceptAPI:               "*/*",
		AcceptEncoding:          "gzip, deflate, br, zstd",
		AcceptLanguage:          "en-US,en;q=0.9",
		NavPriority:             "u=0, i",
		FetchPriority:           "u=1, i",
		ClientHello:             utls.HelloChrome_155,
		RandomTLSExtensionOrder: true,
		HTTP2:                   chromeH2Spec(),
		ExpectedJA4Prefix:       "t13d1517h2",
		NavHeaderOrder:          chromeNavOrder,
		FetchHeaderOrder:        chromeFetchOrder,
		Navigator: NavigatorInfo{
			Platform:            "MacIntel",
			Vendor:              "Google Inc.",
			Languages:           []string{"en-US", "en"},
			HardwareConcurrency: 10,
			DeviceMemoryGB:      8,
			ViewportWidth:       1512,
			ViewportHeight:      982,
			DeviceScaleFactor:   2,
		},
	},
	"chrome_155_linux": {
		ID:                      "chrome_155_linux",
		Name:                    "Chrome 155 (Linux x64)",
		Family:                  FamilyChrome,
		Version:                 "155.0.0.0",
		OS:                      "Linux x86_64",
		Description:             "Linux Desktop Chrome 155 TLS + HTTP/2 persona",
		UserAgent:               "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36",
		SecCHUA:                 `"Chromium";v="155", "Not.A/Brand";v="24", "Google Chrome";v="155"`,
		SecCHUAMobile:           "?0",
		SecCHUAPlatform:         `"Linux"`,
		SendsClientHints:        true,
		AcceptDocument:          "text/html,application/xhtml+xml,application/xml;q=0.9,image/jxl,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7",
		AcceptAPI:               "*/*",
		AcceptEncoding:          "gzip, deflate, br, zstd",
		AcceptLanguage:          "en-US,en;q=0.9",
		NavPriority:             "u=0, i",
		FetchPriority:           "u=1, i",
		ClientHello:             utls.HelloChrome_155,
		RandomTLSExtensionOrder: true,
		HTTP2:                   chromeH2Spec(),
		ExpectedJA4Prefix:       "t13d1517h2",
		NavHeaderOrder:          chromeNavOrder,
		FetchHeaderOrder:        chromeFetchOrder,
		Navigator: NavigatorInfo{
			Platform:            "Linux x86_64",
			Vendor:              "Google Inc.",
			Languages:           []string{"en-US", "en"},
			HardwareConcurrency: 8,
			DeviceMemoryGB:      8,
			ViewportWidth:       1440,
			ViewportHeight:      900,
			DeviceScaleFactor:   1,
		},
	},
	"chrome_155_android": {
		ID:                      "chrome_155_android",
		Name:                    "Chrome 155 Mobile (Android)",
		Family:                  FamilyChrome,
		Version:                 "155.0.0.0",
		OS:                      "Android 15",
		Mobile:                  true,
		Description:             "Android mobile Pixel Chromium profile with Mobile Client Hints & viewport",
		UserAgent:               "Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Mobile Safari/537.36",
		SecCHUA:                 `"Chromium";v="155", "Not.A/Brand";v="24", "Google Chrome";v="155"`,
		SecCHUAMobile:           "?1",
		SecCHUAPlatform:         `"Android"`,
		SendsClientHints:        true,
		AcceptDocument:          "text/html,application/xhtml+xml,application/xml;q=0.9,image/jxl,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7",
		AcceptAPI:               "*/*",
		AcceptEncoding:          "gzip, deflate, br, zstd",
		AcceptLanguage:          "en-US,en;q=0.9",
		NavPriority:             "u=0, i",
		FetchPriority:           "u=1, i",
		ClientHello:             utls.HelloChrome_155,
		RandomTLSExtensionOrder: true,
		HTTP2:                   chromeH2Spec(),
		ExpectedJA4Prefix:       "t13d1517h2",
		NavHeaderOrder:          chromeNavOrder,
		FetchHeaderOrder:        chromeFetchOrder,
		Navigator: NavigatorInfo{
			Platform:            "Linux armv8l",
			Vendor:              "Google Inc.",
			Languages:           []string{"en-US", "en"},
			HardwareConcurrency: 8,
			DeviceMemoryGB:      8,
			MaxTouchPoints:      5,
			ViewportWidth:       412,
			ViewportHeight:      915,
			DeviceScaleFactor:   2.625,
			Mobile:              true,
		},
	},
	"edge_133_win": {
		ID:                      "edge_133_win",
		Name:                    "Microsoft Edge 133 (Windows 11)",
		Family:                  FamilyEdge,
		Version:                 "133.0.0.0",
		OS:                      "Windows 11",
		Description:             "Microsoft Edge 133 Windows profile with Edge Brand Client Hints",
		UserAgent:               "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/133.0.0.0 Safari/537.36 Edg/133.0.0.0",
		SecCHUA:                 `"Not(A:Brand";v="99", "Microsoft Edge";v="133", "Chromium";v="133"`,
		SecCHUAMobile:           "?0",
		SecCHUAPlatform:         `"Windows"`,
		SendsClientHints:        true,
		AcceptDocument:          "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7",
		AcceptAPI:               "*/*",
		AcceptEncoding:          "gzip, deflate, br, zstd",
		AcceptLanguage:          "en-US,en;q=0.9",
		NavPriority:             "u=0, i",
		FetchPriority:           "u=1, i",
		ClientHello:             utls.HelloChrome_133,
		RandomTLSExtensionOrder: true,
		HTTP2:                   chromeH2Spec(),
		ExpectedJA4Prefix:       "t13d1516h2",
		NavHeaderOrder:          chromeNavOrder,
		FetchHeaderOrder:        chromeFetchOrder,
		Navigator: NavigatorInfo{
			Platform:            "Win32",
			Vendor:              "Google Inc.",
			Languages:           []string{"en-US", "en"},
			HardwareConcurrency: 8,
			DeviceMemoryGB:      8,
			ViewportWidth:       1440,
			ViewportHeight:      900,
			DeviceScaleFactor:   1,
		},
	},
	"firefox_148_win": {
		ID:                      "firefox_148_win",
		Name:                    "Firefox 148 (Windows 11)",
		Family:                  FamilyFirefox,
		Version:                 "148.0",
		OS:                      "Windows 11",
		Description:             "Mozilla NSS TLS 1.3 + Gecko HTTP/2 (m,p,a,s & Window 131072) profile",
		UserAgent:               "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:148.0) Gecko/20100101 Firefox/148.0",
		SendsClientHints:        false,
		AcceptDocument:          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		AcceptAPI:               "*/*",
		AcceptEncoding:          "gzip, deflate, br, zstd",
		AcceptLanguage:          "en-US,en;q=0.5",
		NavPriority:             "u=0, i",
		FetchPriority:           "u=4",
		ClientHello:             utls.HelloFirefox_148,
		RandomTLSExtensionOrder: false,
		HTTP2:                   firefoxH2Spec(),
		ExpectedJA4Prefix:       "t13d1715h2",
		NavHeaderOrder:          firefoxNavOrder,
		FetchHeaderOrder:        firefoxNavOrder,
		Navigator: NavigatorInfo{
			Platform:            "Win32",
			Vendor:              "",
			Languages:           []string{"en-US", "en"},
			HardwareConcurrency: 8,
			ViewportWidth:       1440,
			ViewportHeight:      900,
			DeviceScaleFactor:   1,
		},
	},
	"safari_26_3_mac": {
		ID:                      "safari_26_3_mac",
		Name:                    "Safari 26.3 (macOS)",
		Family:                  FamilySafari,
		Version:                 "26.3",
		OS:                      "macOS Sequoia",
		Description:             "Apple SecureTransport TLS + WebKit HTTP/2 (m,s,p,a, no zstd, no Client Hints)",
		UserAgent:               "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.3 Safari/605.1.15",
		SendsClientHints:        false,
		AcceptDocument:          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		AcceptAPI:               "*/*",
		AcceptEncoding:          "gzip, deflate, br",
		AcceptLanguage:          "en-US,en;q=0.9",
		NavPriority:             "u=0, i",
		FetchPriority:           "u=3, i",
		ClientHello:             utls.HelloSafari_26_3,
		RandomTLSExtensionOrder: false,
		HTTP2:                   safariH2Spec(),
		ExpectedJA4Prefix:       "t13d2013h2",
		NavHeaderOrder:          safariNavOrder,
		FetchHeaderOrder:        safariNavOrder,
		Navigator: NavigatorInfo{
			Platform:            "MacIntel",
			Vendor:              "Apple Computer, Inc.",
			Languages:           []string{"en-US", "en"},
			HardwareConcurrency: 8,
			ViewportWidth:       1440,
			ViewportHeight:      900,
			DeviceScaleFactor:   2,
		},
	},
	"safari_16_ios": {
		ID:                      "safari_16_ios",
		Name:                    "Safari Mobile (iOS)",
		Family:                  FamilySafari,
		Version:                 "16.0",
		OS:                      "iOS",
		Mobile:                  true,
		Description:             "Mobile Safari on iPhone WebKit HTTP/2 + iOS TLS profile",
		UserAgent:               "Mozilla/5.0 (iPhone; CPU iPhone OS 18_3 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.3 Mobile/15E148 Safari/604.1",
		SendsClientHints:        false,
		AcceptDocument:          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		AcceptAPI:               "*/*",
		AcceptEncoding:          "gzip, deflate, br",
		AcceptLanguage:          "en-US,en;q=0.9",
		NavPriority:             "u=0, i",
		FetchPriority:           "u=3, i",
		ClientHello:             utls.HelloIOS_16_0,
		RandomTLSExtensionOrder: false,
		HTTP2:                   safariH2Spec(),
		ExpectedJA4Prefix:       "t13d",
		NavHeaderOrder:          safariNavOrder,
		FetchHeaderOrder:        safariNavOrder,
		Navigator: NavigatorInfo{
			Platform:            "iPhone",
			Vendor:              "Apple Computer, Inc.",
			Languages:           []string{"en-US", "en"},
			HardwareConcurrency: 6,
			MaxTouchPoints:      5,
			ViewportWidth:       393,
			ViewportHeight:      852,
			DeviceScaleFactor:   3,
			Mobile:              true,
		},
	},
}

var aliases = map[string]string{
	"default":        "chrome_155_win",
	"chrome":         "chrome_155_win",
	"chrome155":      "chrome_155_win",
	"chrome_win":     "chrome_155_win",
	"chrome_mac":     "chrome_155_mac",
	"chrome_linux":   "chrome_155_linux",
	"chrome_android": "chrome_155_android",
	"android":        "chrome_155_android",
	"edge":           "edge_133_win",
	"firefox":        "firefox_148_win",
	"firefox148":     "firefox_148_win",
	"firefox_win":    "firefox_148_win",
	"safari":         "safari_26_3_mac",
	"safari_mac":     "safari_26_3_mac",
	"ios":            "safari_16_ios",
	"iphone":         "safari_16_ios",
	"safari_ios":     "safari_16_ios",
}

func Resolve(name string) (BrowserProfile, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		key = "chrome_155_win"
	}
	if mapped, ok := aliases[key]; ok {
		key = mapped
	}
	p, ok := catalog[key]
	return p, ok
}

func Default() BrowserProfile {
	return catalog["chrome_155_win"]
}

type ProfileSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Family      Family `json:"family"`
	OS          string `json:"os"`
	Mobile      bool   `json:"mobile"`
	Description string `json:"description"`
	UserAgent   string `json:"user_agent"`
	AkamaiH2    string `json:"akamai_h2"`
	ClientHints bool   `json:"client_hints"`
}

func List() []BrowserProfile {
	keys := make([]string, 0, len(catalog))
	for k := range catalog {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]BrowserProfile, 0, len(keys))
	for _, k := range keys {
		out = append(out, catalog[k])
	}
	return out
}

func Summaries() []ProfileSummary {
	all := List()
	out := make([]ProfileSummary, 0, len(all))
	for _, p := range all {
		out = append(out, ProfileSummary{
			ID:          p.ID,
			Name:        p.Name,
			Family:      p.Family,
			OS:          p.OS,
			Mobile:      p.Mobile,
			Description: p.Description,
			UserAgent:   p.UserAgent,
			AkamaiH2:    p.AkamaiString(),
			ClientHints: p.SendsClientHints,
		})
	}
	return out
}
