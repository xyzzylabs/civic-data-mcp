package publichttp

import (
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestPublicDestinations(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "::1", "10.0.1.1", "fc00::1", "::ffff:192.168.10.1", "169.254.169.254", "0.0.0.0", "100.64.1.1", "198.18.1.1", "2001:db8::1"} {
		if public(netip.MustParseAddr(ip)) {
			t.Error(ip)
		}
	}
	if !public(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("public ip")
	}
}

type fakeTransport func(*http.Request) (*http.Response, error)

func (f fakeTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestClientBoundaries(t *testing.T) {
	for _, tc := range []struct {
		client  *http.Client
		headers time.Duration
	}{{NewClient(), 40 * time.Second}, {portalClient, 75 * time.Second}} {
		client := tc.client
		tr := client.Transport.(*http.Transport)
		if client.Timeout != 2*time.Minute || tr.Proxy != nil || tr.DialContext == nil || tr.TLSHandshakeTimeout != 10*time.Second || tr.ResponseHeaderTimeout != tc.headers || tr.IdleConnTimeout != 30*time.Second || tr.MaxResponseHeaderBytes != 1<<20 {
			t.Fatal("unexpected HTTPS transport policy")
		}
		if client.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
			t.Fatal("unexpected automatic redirect")
		}
	}
	if _, err := dial(t.Context(), "tcp", "example.org:80"); err == nil {
		t.Fatal("accepted non-HTTPS port")
	}
}

func TestPortalResponsePolicy(t *testing.T) {
	const addr = "https://example.org/a"
	for _, tc := range []struct {
		status     int
		length     int64
		body, code string
	}{
		{200, 2, "ok", ""}, {200, 3, "abc", "budget_exceeded"}, {200, -1, "abc", "budget_exceeded"},
		{301, 0, "", "moved"}, {302, 0, "", "moved"}, {307, 0, "", "fetch_failed"},
		{400, 0, "", "invalid_request"}, {404, 0, "", "not_found"}, {416, 0, "", "fetch_failed"},
		{429, 0, "", "rate_limited"}, {500, 0, "", "fetch_failed"},
	} {
		c := NewClient()
		calls := 0
		c.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.Method != "GET" || req.URL.String() != addr || req.UserAgent() != "civic-data-mcp/0.23 (public data client)" {
				t.Fatal("unexpected request")
			}
			return &http.Response{StatusCode: tc.status, ContentLength: tc.length, Header: http.Header{"Location": []string{addr + "/other"}}, Body: io.NopCloser(strings.NewReader(tc.body)), Request: req}, nil
		})
		b, err := readPortal(t.Context(), c, addr, 2)
		if calls != 1 || IsRangeRejected(err) != (tc.status == 416) {
			t.Fatal(calls, tc, err)
		}
		switch tc.code {
		case "":
			if err != nil || string(b) != tc.body {
				t.Fatal(tc, b, err)
			}
		case "moved":
			if loc, ok := err.(*PortalLocation); !ok || loc.URL != addr+"/other" || strings.Contains(loc.Error(), "other") {
				t.Fatal(tc, err)
			}
		default:
			if e, ok := err.(*snapshot.Error); !ok || e.Code != tc.code || b != nil {
				t.Fatal(tc, b, err)
			}
		}
	}
}

func TestRejectInvalidEndpointBeforeDial(t *testing.T) {
	c := NewClient()
	c.Transport = fakeTransport(func(*http.Request) (*http.Response, error) { t.Fatal("unexpected request"); return nil, nil })
	for _, raw := range []string{"http://example.org", "https://user@example.org", "https://example.org:443", "https://example.org/#x"} {
		_, err := readPortal(t.Context(), c, raw, 10)
		if e, ok := err.(*snapshot.Error); !ok || e.Code != "invalid_request" {
			t.Fatal(raw, err)
		}
	}
}
