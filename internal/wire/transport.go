package wire

import (
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/andybalholm/brotli"
	http "github.com/bogdanfinn/fhttp"
	"github.com/bogdanfinn/fhttp/http2"
	utls "github.com/bogdanfinn/utls"
	"github.com/klauspost/compress/zstd"

	"mirage/internal/profiles"
)

type Options struct {
	RestrictPrivateNet bool
	MaxBodyBytes       int64
	Timeout            time.Duration
}

type RequestSpec struct {
	Method         string
	TargetURL      *url.URL
	InitiatorURL   *url.URL
	Role           RequestRole
	ReferrerPolicy string
	CookieHeader   string
	ContentType    string
	Body           []byte
	ExtraHeaders   map[string]string
	ProxyURL       *url.URL
	ForceHTTP1     bool
	SubresourceAs  string
}

type Timings struct {
	DNSms      float64 `json:"dns_ms"`
	TCPms      float64 `json:"tcp_ms"`
	TLSms      float64 `json:"tls_ms"`
	TTFBms     float64 `json:"ttfb_ms"`
	Downloadms float64 `json:"download_ms"`
	TotalMS    float64 `json:"total_ms"`
}

type OrderedHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type Response struct {
	StatusCode      int             `json:"status_code"`
	Status          string          `json:"status"`
	Proto           string          `json:"proto"`
	RemoteIP        string          `json:"remote_ip"`
	TLSCipher       string          `json:"tls_cipher,omitempty"`
	TLSVersion      string          `json:"tls_version,omitempty"`
	ReusedConn      bool            `json:"reused_conn"`
	SentHeaders     []OrderedHeader `json:"sent_headers"`
	SentPseudoOrder []string        `json:"sent_pseudo_order"`
	ResponseHeaders []OrderedHeader `json:"response_headers"`
	SetCookies      []string        `json:"set_cookies,omitempty"`
	Body            []byte          `json:"-"`
	EncodedSize     int64           `json:"encoded_size"`
	DecodedSize     int64           `json:"decoded_size"`
	ContentEncoding string          `json:"content_encoding,omitempty"`
	Timings         Timings         `json:"timings"`
}

type cachedH2Conn struct {
	cc       *http2.ClientConn
	remoteIP string
	cipher   string
	tlsVer   string
}

type Transport struct {
	opts    Options
	mu      sync.Mutex
	h2Pool  map[string]*cachedH2Conn
}

func NewTransport(opts Options) *Transport {
	if opts.MaxBodyBytes <= 0 {
		opts.MaxBodyBytes = 8 * 1024 * 1024
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 25 * time.Second
	}
	return &Transport{
		opts:   opts,
		h2Pool: make(map[string]*cachedH2Conn),
	}
}

func hostPortForURL(u *url.URL) string {
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		if strings.EqualFold(u.Scheme, "https") {
			port = "443"
		} else {
			port = "80"
		}
	}
	return net.JoinHostPort(host, port)
}

func tlsVersionName(v uint16) string {
	switch v {
	case tls.VersionTLS13:
		return "TLSv1.3"
	case tls.VersionTLS12:
		return "TLSv1.2"
	default:
		return fmt.Sprintf("0x%04x", v)
	}
}

func (t *Transport) poolKey(prof profiles.BrowserProfile, target *url.URL, proxyURL *url.URL) string {
	pStr := ""
	if proxyURL != nil {
		pStr = proxyURL.String()
	}
	return prof.ID + "|" + strings.ToLower(target.Scheme) + "|" + strings.ToLower(hostPortForURL(target)) + "|" + pStr
}

func (t *Transport) getPooledH2(key string) *cachedH2Conn {
	t.mu.Lock()
	defer t.mu.Unlock()
	c, ok := t.h2Pool[key]
	if !ok || c.cc == nil || !c.cc.CanTakeNewRequest() {
		delete(t.h2Pool, key)
		return nil
	}
	return c
}

func (t *Transport) setPooledH2(key string, c *cachedH2Conn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.h2Pool) > 128 {
		for k := range t.h2Pool {
			delete(t.h2Pool, k)
			break
		}
	}
	t.h2Pool[key] = c
}

func (t *Transport) ClearPool() {
	t.mu.Lock()
	for k, c := range t.h2Pool {
		if c.cc != nil {
			_ = c.cc.Close()
		}
		delete(t.h2Pool, k)
	}
	t.mu.Unlock()
}

func (t *Transport) Execute(ctx context.Context, prof profiles.BrowserProfile, spec RequestSpec) (*Response, error) {
	if spec.TargetURL == nil {
		return nil, fmt.Errorf("missing target URL")
	}
	scheme := strings.ToLower(spec.TargetURL.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("blocked non-HTTP scheme %q", spec.TargetURL.Scheme)
	}

	reqCtx, cancel := context.WithTimeout(ctx, t.opts.Timeout)
	defer cancel()

	tStart := time.Now()
	method := strings.ToUpper(strings.TrimSpace(spec.Method))
	if method == "" {
		method = "GET"
	}

	hdrs, order := BuildHeaders(prof, HeaderSpec{
		Method:         method,
		TargetURL:      spec.TargetURL,
		InitiatorURL:   spec.InitiatorURL,
		Role:           spec.Role,
		ReferrerPolicy: spec.ReferrerPolicy,
		CookieHeader:   spec.CookieHeader,
		ContentType:    spec.ContentType,
		ContentLength:  int64(len(spec.Body)),
		ExtraHeaders:   spec.ExtraHeaders,
		SubresourceAs:  spec.SubresourceAs,
	})

	sentHeaders := make([]OrderedHeader, 0, len(order))
	for _, k := range order {
		for _, v := range hdrs.Values(k) {
			sentHeaders = append(sentHeaders, OrderedHeader{Name: k, Value: v})
		}
	}

	buildReq := func() (*http.Request, error) {
		var bodyReader io.Reader
		if len(spec.Body) > 0 {
			bodyReader = bytes.NewReader(spec.Body)
		}
		req, err := http.NewRequestWithContext(reqCtx, method, spec.TargetURL.String(), bodyReader)
		if err != nil {
			return nil, err
		}
		req.ContentLength = int64(len(spec.Body))
		if len(spec.Body) > 0 {
			req.GetBody = func() (io.ReadCloser, error) {
				return io.NopCloser(bytes.NewReader(spec.Body)), nil
			}
		}
		req.Header = hdrs.Clone()
		return req, nil
	}

	var resp *http.Response
	var timings Timings
	var remoteIP, cipherName, tlsVer string
	var reused bool

	if scheme == "https" && !spec.ForceHTTP1 {
		key := t.poolKey(prof, spec.TargetURL, spec.ProxyURL)
		if pooled := t.getPooledH2(key); pooled != nil {
			req, err := buildReq()
			if err != nil {
				return nil, err
			}
			tWait := time.Now()
			r, err := pooled.cc.RoundTrip(req)
			if err == nil {
				resp = r
				reused = true
				remoteIP = pooled.remoteIP
				cipherName = pooled.cipher
				tlsVer = pooled.tlsVer
				timings.TTFBms = float64(time.Since(tWait).Microseconds()) / 1000.0
			} else {
				t.mu.Lock()
				delete(t.h2Pool, key)
				t.mu.Unlock()
			}
		}
	}

	if resp == nil {
		dialRes, err := dialTarget(reqCtx, hostPortForURL(spec.TargetURL), t.opts.RestrictPrivateNet, spec.ProxyURL)
		if err != nil {
			return nil, err
		}
		timings.DNSms = dialRes.DNSms
		timings.TCPms = dialRes.TCPms
		remoteIP = dialRes.RemoteIP

		req, err := buildReq()
		if err != nil {
			_ = dialRes.Conn.Close()
			return nil, err
		}

		if scheme == "https" {
			tTLS := time.Now()
			var uConn *utls.UConn
			if prof.Family == profiles.FamilySafari && !spec.ForceHTTP1 {
				if customSpec, sErr := utls.UTLSIdToSpec(prof.ClientHello); sErr == nil {
					for _, ext := range customSpec.Extensions {
						if ccExt, ok := ext.(*utls.UtlsCompressCertExtension); ok {
							ccExt.Algorithms = []utls.CertCompressionAlgo{
								utls.CertCompressionZlib,
								utls.CertCompressionBrotli,
							}
						}
					}
					uConn = utls.UClient(
						dialRes.Conn,
						&utls.Config{ServerName: spec.TargetURL.Hostname()},
						utls.HelloCustom,
						prof.RandomTLSExtensionOrder,
						false,
						false,
					)
					_ = uConn.ApplyPreset(&customSpec)
				}
			}
			if uConn == nil {
				uConn = utls.UClient(
					dialRes.Conn,
					&utls.Config{ServerName: spec.TargetURL.Hostname()},
					prof.ClientHello,
					prof.RandomTLSExtensionOrder,
					spec.ForceHTTP1,
					false,
				)
			}
			if err := uConn.HandshakeContext(reqCtx); err != nil {
				_ = dialRes.Conn.Close()
				return nil, fmt.Errorf("uTLS handshake failed: %w", err)
			}
			timings.TLSms = float64(time.Since(tTLS).Microseconds()) / 1000.0
			state := uConn.ConnectionState()
			cipherName = tls.CipherSuiteName(state.CipherSuite)
			tlsVer = tlsVersionName(state.Version)

			if state.NegotiatedProtocol == "h2" && !spec.ForceHTTP1 {
				h2t := &http2.Transport{
					Settings:       prof.HTTP2.Settings,
					SettingsOrder:  prof.HTTP2.SettingsOrder,
					ConnectionFlow: prof.HTTP2.ConnectionFlow,
					HeaderPriority: prof.HTTP2.HeaderPriority,
				}
				cc, err := h2t.NewClientConn(uConn)
				if err != nil {
					_ = uConn.Close()
					return nil, fmt.Errorf("HTTP/2 setup failed: %w", err)
				}
				t.setPooledH2(t.poolKey(prof, spec.TargetURL, spec.ProxyURL), &cachedH2Conn{
					cc:       cc,
					remoteIP: remoteIP,
					cipher:   cipherName,
					tlsVer:   tlsVer,
				})
				tWait := time.Now()
				resp, err = cc.RoundTrip(req)
				if err != nil {
					return nil, fmt.Errorf("HTTP/2 request failed: %w", err)
				}
				timings.TTFBms = float64(time.Since(tWait).Microseconds()) / 1000.0
			} else {
				defer uConn.Close()
				tWait := time.Now()
				resp, err = roundTripHTTP1(uConn, req)
				if err != nil {
					return nil, err
				}
				timings.TTFBms = float64(time.Since(tWait).Microseconds()) / 1000.0
			}
		} else {
			defer dialRes.Conn.Close()
			tWait := time.Now()
			resp, err = roundTripHTTP1(dialRes.Conn, req)
			if err != nil {
				return nil, err
			}
			timings.TTFBms = float64(time.Since(tWait).Microseconds()) / 1000.0
		}
	}

	defer resp.Body.Close()

	tDL := time.Now()
	limited := io.LimitReader(resp.Body, t.opts.MaxBodyBytes+1)
	rawBytes, err := io.ReadAll(limited)
	timings.Downloadms = float64(time.Since(tDL).Microseconds()) / 1000.0
	if err != nil {
		return nil, fmt.Errorf("reading response body failed: %w", err)
	}
	if int64(len(rawBytes)) > t.opts.MaxBodyBytes {
		return nil, fmt.Errorf("response exceeds max body limit (%d bytes)", t.opts.MaxBodyBytes)
	}

	ce := strings.TrimSpace(strings.ToLower(resp.Header.Get("Content-Encoding")))
	decoded, err := DecodeBody(ce, rawBytes, t.opts.MaxBodyBytes)
	if err != nil {
		return nil, fmt.Errorf("decoding %q body failed: %w", ce, err)
	}

	timings.TotalMS = float64(time.Since(tStart).Microseconds()) / 1000.0

	var respHeaders []OrderedHeader
	for k, vals := range resp.Header {
		for _, v := range vals {
			respHeaders = append(respHeaders, OrderedHeader{Name: k, Value: v})
		}
	}
	setCookies := resp.Header.Values("Set-Cookie")

	return &Response{
		StatusCode:      resp.StatusCode,
		Status:          resp.Status,
		Proto:           resp.Proto,
		RemoteIP:        remoteIP,
		TLSCipher:       cipherName,
		TLSVersion:      tlsVer,
		ReusedConn:      reused,
		SentHeaders:     sentHeaders,
		SentPseudoOrder: append([]string(nil), prof.HTTP2.PseudoOrder...),
		ResponseHeaders: respHeaders,
		SetCookies:      setCookies,
		Body:            decoded,
		EncodedSize:     int64(len(rawBytes)),
		DecodedSize:     int64(len(decoded)),
		ContentEncoding: ce,
		Timings:         timings,
	}, nil
}

func roundTripHTTP1(conn net.Conn, req *http.Request) (*http.Response, error) {
	if err := req.Write(conn); err != nil {
		return nil, fmt.Errorf("HTTP/1.1 write failed: %w", err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		return nil, fmt.Errorf("HTTP/1.1 read failed: %w", err)
	}
	return resp, nil
}

func DecodeBody(contentEncoding string, raw []byte, maxBytes int64) ([]byte, error) {
	if len(raw) == 0 || contentEncoding == "" || contentEncoding == "identity" {
		return raw, nil
	}
	// Apply outermost encoding in reverse if stacked (e.g. "gzip, br" -> first br, then gzip).
	encs := strings.Split(contentEncoding, ",")
	cur := raw
	for i := len(encs) - 1; i >= 0; i-- {
		enc := strings.TrimSpace(strings.ToLower(encs[i]))
		if enc == "" || enc == "identity" {
			continue
		}
		var r io.Reader
		switch enc {
		case "br":
			r = brotli.NewReader(bytes.NewReader(cur))
		case "zstd":
			zr, err := zstd.NewReader(bytes.NewReader(cur))
			if err != nil {
				return nil, err
			}
			out, readErr := io.ReadAll(io.LimitReader(zr, maxBytes+1))
			zr.Close()
			if readErr != nil {
				return nil, readErr
			}
			if int64(len(out)) > maxBytes {
				return nil, fmt.Errorf("decompressed body exceeds limit")
			}
			cur = out
			continue
		case "gzip":
			gr, err := gzip.NewReader(bytes.NewReader(cur))
			if err != nil {
				return nil, err
			}
			out, readErr := io.ReadAll(io.LimitReader(gr, maxBytes+1))
			_ = gr.Close()
			if readErr != nil {
				return nil, readErr
			}
			if int64(len(out)) > maxBytes {
				return nil, fmt.Errorf("decompressed body exceeds limit")
			}
			cur = out
			continue
		case "deflate":
			zr, zErr := zlib.NewReader(bytes.NewReader(cur))
			if zErr == nil {
				out, readErr := io.ReadAll(io.LimitReader(zr, maxBytes+1))
				_ = zr.Close()
				if readErr != nil {
					return nil, readErr
				}
				if int64(len(out)) > maxBytes {
					return nil, fmt.Errorf("decompressed body exceeds limit")
				}
				cur = out
				continue
			}
			fr := flate.NewReader(bytes.NewReader(cur))
			out, readErr := io.ReadAll(io.LimitReader(fr, maxBytes+1))
			_ = fr.Close()
			if readErr != nil {
				return nil, readErr
			}
			if int64(len(out)) > maxBytes {
				return nil, fmt.Errorf("decompressed body exceeds limit")
			}
			cur = out
			continue
		default:
			continue
		}
		out, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
		if err != nil {
			return nil, err
		}
		if int64(len(out)) > maxBytes {
			return nil, fmt.Errorf("decompressed body exceeds limit")
		}
		cur = out
	}
	return cur, nil
}
