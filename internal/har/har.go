package har

import (
	"fmt"
	"strings"
	"time"

	"mirage/internal/wire"
)

type NameValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type Creator struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type Request struct {
	Method      string      `json:"method"`
	URL         string      `json:"url"`
	HTTPVersion string      `json:"httpVersion"`
	Headers     []NameValue `json:"headers"`
	HeadersSize int         `json:"headersSize"`
	BodySize    int         `json:"bodySize"`
}

type Content struct {
	Size     int64  `json:"size"`
	MimeType string `json:"mimeType"`
}

type Response struct {
	Status      int         `json:"status"`
	StatusText  string      `json:"statusText"`
	HTTPVersion string      `json:"httpVersion"`
	Headers     []NameValue `json:"headers"`
	Content     Content     `json:"content"`
	HeadersSize int         `json:"headersSize"`
	BodySize    int64       `json:"bodySize"`
}

type Timings struct {
	DNS     float64 `json:"dns"`
	Connect float64 `json:"connect"`
	SSL     float64 `json:"ssl"`
	Send    float64 `json:"send"`
	Wait    float64 `json:"wait"`
	Receive float64 `json:"receive"`
}

type Entry struct {
	StartedDateTime string   `json:"startedDateTime"`
	Time            float64  `json:"time"`
	Request         Request  `json:"request"`
	Response        Response `json:"response"`
	Timings         Timings  `json:"timings"`
	ServerIPAddress string   `json:"serverIPAddress,omitempty"`
	ProfileID       string   `json:"_profile,omitempty"`
	TLSCipher       string   `json:"_tlsCipher,omitempty"`
}

type Log struct {
	Version string  `json:"version"`
	Creator Creator `json:"creator"`
	Entries []Entry `json:"entries"`
}

type Archive struct {
	Log Log `json:"log"`
}

func BuildEntry(started time.Time, profileID, method, targetURL string, reqBodyLen int, wResp *wire.Response, contentType string) Entry {
	reqHdrs := make([]NameValue, 0, len(wResp.SentHeaders))
	for _, h := range wResp.SentHeaders {
		reqHdrs = append(reqHdrs, NameValue{Name: h.Name, Value: h.Value})
	}
	respHdrs := make([]NameValue, 0, len(wResp.ResponseHeaders))
	for _, h := range wResp.ResponseHeaders {
		respHdrs = append(respHdrs, NameValue{Name: h.Name, Value: h.Value})
	}
	mime := contentType
	if mime == "" {
		mime = "application/octet-stream"
	}
	return Entry{
		StartedDateTime: started.UTC().Format(time.RFC3339Nano),
		Time:            wResp.Timings.TotalMS,
		Request: Request{
			Method:      method,
			URL:         targetURL,
			HTTPVersion: wResp.Proto,
			Headers:     reqHdrs,
			HeadersSize: -1,
			BodySize:    reqBodyLen,
		},
		Response: Response{
			Status:      wResp.StatusCode,
			StatusText:  wResp.Status,
			HTTPVersion: wResp.Proto,
			Headers:     respHdrs,
			Content: Content{
				Size:     wResp.DecodedSize,
				MimeType: mime,
			},
			HeadersSize: -1,
			BodySize:    wResp.EncodedSize,
		},
		Timings: Timings{
			DNS:     wResp.Timings.DNSms,
			Connect: wResp.Timings.TCPms,
			SSL:     wResp.Timings.TLSms,
			Send:    0.1,
			Wait:    wResp.Timings.TTFBms,
			Receive: wResp.Timings.Downloadms,
		},
		ServerIPAddress: wResp.RemoteIP,
		ProfileID:       profileID,
		TLSCipher:       wResp.TLSCipher,
	}
}

func NewArchive(entries []Entry) Archive {
	copied := make([]Entry, len(entries))
	copy(copied, entries)
	return Archive{
		Log: Log{
			Version: "1.2",
			Creator: Creator{Name: "Mirage", Version: "1.0.0"},
			Entries: copied,
		},
	}
}

func BuildCurlSnippet(method, targetURL string, hdrs []wire.OrderedHeader) string {
	var parts []string
	parts = append(parts, fmt.Sprintf("curl -X %s %q", method, targetURL))
	for _, h := range hdrs {
		parts = append(parts, fmt.Sprintf("  -H %q", h.Name+": "+h.Value))
	}
	return strings.Join(parts, " \\\n")
}
