package profiles_test

import (
	"testing"

	"mirage/internal/profiles"
)

func TestProfileCatalogAndWireAccuracy(t *testing.T) {
	all := profiles.List()
	if len(all) < 7 {
		t.Fatalf("expected at least 7 browser profiles, got %d", len(all))
	}

	chrome, ok := profiles.Resolve("chrome")
	if !ok {
		t.Fatalf("expected alias 'chrome' to resolve")
	}
	if chrome.ID != "chrome_155_win" {
		t.Fatalf("expected chrome alias -> chrome_155_win, got %s", chrome.ID)
	}
	if chrome.HTTP2.ConnectionFlow != 15663105 {
		t.Fatalf("unexpected Chrome connection flow: %d", chrome.HTTP2.ConnectionFlow)
	}
	if got := chrome.AkamaiString(); got != "1:65536;2:0;4:6291456;6:262144|15663105|0|m,a,s,p" {
		t.Fatalf("Chrome Akamai fingerprint mismatch: %s", got)
	}
	if !chrome.SendsClientHints || chrome.SecCHUA == "" {
		t.Fatalf("expected Chrome to send Client Hints")
	}
	if !chrome.RandomTLSExtensionOrder {
		t.Fatalf("expected modern Chrome to enable TLS extension shuffling")
	}

	ff, ok := profiles.Resolve("firefox_148_win")
	if !ok {
		t.Fatalf("expected firefox_148_win")
	}
	if ff.SendsClientHints {
		t.Fatalf("Firefox must not send sec-ch-ua headers")
	}
	if got := ff.AkamaiString(); got != "1:65536;2:0;4:131072;5:16384|12517377|0|m,p,a,s" {
		t.Fatalf("Firefox Akamai fingerprint mismatch: %s", got)
	}

	safari, ok := profiles.Resolve("safari")
	if !ok {
		t.Fatalf("expected safari alias")
	}
	if safari.SendsClientHints {
		t.Fatalf("Safari must not send sec-ch-ua headers")
	}
	if got := safari.AkamaiString(); got != "2:0;3:100;4:2097152;9:1|10420225|0|m,s,p,a" {
		t.Fatalf("Safari Akamai fingerprint mismatch: %s", got)
	}
	if safari.AcceptEncoding != "gzip, deflate, br" {
		t.Fatalf("Safari Accept-Encoding mismatch: %s", safari.AcceptEncoding)
	}

	if _, ok := profiles.Resolve("nonexistent_browser_999"); ok {
		t.Fatalf("expected unknown profile resolution to fail")
	}
}
