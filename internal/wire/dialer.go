package wire

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	utls "github.com/bogdanfinn/utls"
	xproxy "golang.org/x/net/proxy"
)

var cgnatRange = mustCIDR("100.64.0.0/10")
var benchRange = mustCIDR("198.18.0.0/15")

func mustCIDR(cidr string) *net.IPNet {
	_, n, err := net.ParseCIDR(cidr)
	if err != nil {
		panic(err)
	}
	return n
}

// CheckPublicIP rejects loopback, private RFC1918, link-local/cloud metadata, CGNAT,
// multicast, unspecified, and IPv4-mapped local addresses so public hosted instances
// cannot be abused for SSRF.
func CheckPublicIP(ip net.IP) error {
	if ip == nil {
		return fmt.Errorf("blocked nil IP")
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || !ip.IsGlobalUnicast() {
		return fmt.Errorf("blocked non-public IP address: %s", ip.String())
	}
	if cgnatRange.Contains(ip) || benchRange.Contains(ip) {
		return fmt.Errorf("blocked carrier/benchmark IP address: %s", ip.String())
	}
	return nil
}

type DialResult struct {
	Conn     net.Conn
	RemoteIP string
	DNSms    float64
	TCPms    float64
}

func dialTarget(ctx context.Context, targetHostPort string, restrictPrivate bool, proxyURL *url.URL) (DialResult, error) {
	host, port, err := net.SplitHostPort(targetHostPort)
	if err != nil {
		return DialResult{}, fmt.Errorf("invalid target host:port %q: %w", targetHostPort, err)
	}

	dialer := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	if restrictPrivate {
		dialer.Control = func(_ string, address string, _ syscall.RawConn) error {
			ipStr, _, err := net.SplitHostPort(address)
			if err != nil {
				ipStr = address
			}
			ip := net.ParseIP(strings.Trim(ipStr, "[]"))
			if ip == nil {
				return fmt.Errorf("blocked unparseable resolved IP: %s", address)
			}
			return CheckPublicIP(ip)
		}
	}

	if proxyURL != nil && proxyURL.Host != "" {
		t0 := time.Now()
		c, err := dialViaProxy(ctx, dialer, targetHostPort, proxyURL, restrictPrivate)
		if err != nil {
			return DialResult{}, err
		}
		tcpMS := float64(time.Since(t0).Microseconds()) / 1000.0
		remote := ""
		if ra := c.RemoteAddr(); ra != nil {
			remote = ra.String()
		}
		return DialResult{Conn: c, RemoteIP: remote, TCPms: tcpMS}, nil
	}

	// Pre-resolve explicitly so we record accurate DNS vs TCP timings and fail fast on blocked IPs.
	var resolvedHost string
	var dnsMS float64
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		if restrictPrivate {
			if err := CheckPublicIP(ip); err != nil {
				return DialResult{}, err
			}
		}
		resolvedHost = ip.String()
	} else {
		if restrictPrivate && (strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") || strings.HasSuffix(strings.ToLower(host), ".local") || strings.HasSuffix(strings.ToLower(host), ".internal")) {
			return DialResult{}, fmt.Errorf("blocked internal hostname: %s", host)
		}
		tDNS := time.Now()
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		dnsMS = float64(time.Since(tDNS).Microseconds()) / 1000.0
		if err != nil || len(ips) == 0 {
			return DialResult{}, fmt.Errorf("DNS resolution failed for %s: %w", host, err)
		}
		var candidate net.IP
		for _, rec := range ips {
			if restrictPrivate {
				if err := CheckPublicIP(rec.IP); err != nil {
					return DialResult{}, err
				}
			}
			if candidate == nil || (candidate.To4() == nil && rec.IP.To4() != nil) {
				candidate = rec.IP
			}
		}
		if candidate == nil {
			return DialResult{}, fmt.Errorf("no dialable IP resolved for %s", host)
		}
		resolvedHost = candidate.String()
	}

	tTCP := time.Now()
	c, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(resolvedHost, port))
	tcpMS := float64(time.Since(tTCP).Microseconds()) / 1000.0
	if err != nil {
		return DialResult{}, err
	}
	return DialResult{
		Conn:     c,
		RemoteIP: net.JoinHostPort(resolvedHost, port),
		DNSms:    dnsMS,
		TCPms:    tcpMS,
	}, nil
}

func dialViaProxy(ctx context.Context, dialer *net.Dialer, targetAddr string, proxyURL *url.URL, restrictPrivate bool) (net.Conn, error) {
	if restrictPrivate {
		return nil, fmt.Errorf("blocked custom outbound proxy in public hosted mode")
	}
	scheme := strings.ToLower(proxyURL.Scheme)
	switch scheme {
	case "socks5", "socks5h":
		var auth *xproxy.Auth
		if proxyURL.User != nil {
			pw, _ := proxyURL.User.Password()
			auth = &xproxy.Auth{User: proxyURL.User.Username(), Password: pw}
		}
		sd, err := xproxy.SOCKS5("tcp", proxyURL.Host, auth, dialer)
		if err != nil {
			return nil, fmt.Errorf("socks5 dialer failed: %w", err)
		}
		if cd, ok := sd.(xproxy.ContextDialer); ok {
			return cd.DialContext(ctx, "tcp", targetAddr)
		}
		return sd.Dial("tcp", targetAddr)

	case "http", "https":
		pAddr := proxyURL.Host
		if !strings.Contains(pAddr, ":") {
			if scheme == "https" {
				pAddr += ":443"
			} else {
				pAddr += ":8080"
			}
		}
		rawConn, err := dialer.DialContext(ctx, "tcp", pAddr)
		if err != nil {
			return nil, err
		}
		if scheme == "https" {
			uConn := utls.UClient(rawConn, &utls.Config{ServerName: proxyURL.Hostname()}, utls.HelloChrome_155, false, false, false)
			if err := uConn.HandshakeContext(ctx); err != nil {
				_ = rawConn.Close()
				return nil, fmt.Errorf("HTTPS proxy TLS failed: %w", err)
			}
			rawConn = uConn
		}
		reqLine := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Connection: Keep-Alive\r\nUser-Agent: Mozilla/5.0\r\n", targetAddr, targetAddr)
		if proxyURL.User != nil {
			pw, _ := proxyURL.User.Password()
			creds := base64.StdEncoding.EncodeToString([]byte(proxyURL.User.Username() + ":" + pw))
			reqLine += "Proxy-Authorization: Basic " + creds + "\r\n"
		}
		reqLine += "\r\n"
		if _, err := io.WriteString(rawConn, reqLine); err != nil {
			_ = rawConn.Close()
			return nil, err
		}
		br := bufio.NewReader(rawConn)
		resp, err := http.ReadResponse(br, &http.Request{Method: "CONNECT"})
		if err != nil {
			_ = rawConn.Close()
			return nil, fmt.Errorf("proxy CONNECT read failed: %w", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != 200 {
			_ = rawConn.Close()
			return nil, fmt.Errorf("proxy CONNECT rejected with status %d", resp.StatusCode)
		}
		return rawConn, nil

	default:
		return nil, fmt.Errorf("unsupported proxy scheme %q (use http, https, socks5)", proxyURL.Scheme)
	}
}
