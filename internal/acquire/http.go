// Package acquire separates opt-in acquisition from offline queries.
package acquire

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/packs"
	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
)

func fail(code, detail string) error { return &snapshot.Error{Code: code, Message: detail} }

func public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, prefix := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001:db8::/32", "2002::/16", "2001::/32", "64:ff9b::/96"} {
		if netip.MustParsePrefix(prefix).Contains(ip) {
			return false
		}
	}
	return ip.Is4() || netip.MustParsePrefix("2000::/3").Contains(ip)
}

// Dial the IP we checked. The original host remains the TLS identity.
func dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port != "443" {
		return nil, fail("fetch_failed", "invalid destination")
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	d := net.Dialer{Timeout: 8 * time.Second}
	for _, ip := range ips {
		if !public(ip) {
			continue
		}
		conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, fail("fetch_failed", "no reachable public destination")
}

var client = &http.Client{
	Timeout:   2 * time.Minute,
	Transport: &http.Transport{DialContext: dial, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 40 * time.Second, IdleConnTimeout: 30 * time.Second, MaxResponseHeaderBytes: 1 << 20},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 || !packs.ValidURL(req.URL.String()) || req.URL.Host != via[0].URL.Host {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

type fetcher func(context.Context, string, io.Writer, int64) (string, error)

func download(ctx context.Context, raw string, w io.Writer, maxBytes int64) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil || !packs.ValidURL(raw) {
		return "", fail("invalid_pack", "invalid source URL")
	}
	req.Header.Set("User-Agent", "civic-data-mcp/0.8 (open data client)")
	resp, err := client.Do(req)
	if err != nil {
		return "", fail("fetch_failed", "cannot reach public HTTPS source")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fail("fetch_failed", "publisher response: "+resp.Status)
	}
	if resp.ContentLength > maxBytes {
		return "", fail("budget_exceeded", "remote source too large")
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return "", fail("fetch_failed", "incomplete download")
	}
	if n > maxBytes {
		return "", fail("budget_exceeded", "remote source too large")
	}
	return resp.Request.URL.String(), nil
}

// Grouped reports on large public tables can take longer than file downloads.
var portalTransport = func() *http.Transport {
	t := client.Transport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 75 * time.Second
	return t
}()

// PortalLocation is returned to the adapter for an explicit publisher check.
// Never log the destination. It may contain credentials or untrusted text.
type PortalLocation struct{ URL string }

func (r *PortalLocation) Error() string { return "portal download moved" }

// ReadPortal uses the same checked public dialer as pinned acquisition.
// The caller constructs and validates the endpoint. Never follow a redirect
// to an unreviewed route, even on the same host.
func ReadPortal(ctx context.Context, raw string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil || req.URL.Scheme != "https" || req.URL.User != nil || req.URL.Port() != "" || req.URL.Fragment != "" {
		return nil, fail("invalid_request", "invalid portal endpoint")
	}
	req.Header.Set("User-Agent", "civic-data-mcp/0.23 (public data client)")
	c := *client
	c.Transport = portalTransport
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req)
	if err != nil {
		if e, ok := err.(net.Error); ok && e.Timeout() {
			return nil, fail("fetch_timeout", "publisher did not respond within the portal time budget")
		}
		return nil, fail("fetch_failed", "cannot reach public portal")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusMovedPermanently, http.StatusFound:
		return nil, &PortalLocation{URL: resp.Header.Get("Location")}
	case http.StatusRequestedRangeNotSatisfiable:
		if req.URL.Host == "api.idescat.cat" {
			return nil, fail("budget_exceeded", "Idescat exceeds the cell limit. Add dimension filters")
		}
		return nil, fail("fetch_failed", "publisher rejected range")
	case http.StatusBadRequest:
		return nil, fail("invalid_request", "publisher rejected this dataset, field or filter")
	case http.StatusTooManyRequests:
		return nil, fail("rate_limited", "portal rate limit reached. Retry later")
	case http.StatusNotFound:
		return nil, fail("not_found", "portal could not find this dataset or resource")
	default:
		return nil, fail("fetch_failed", "publisher response: "+http.StatusText(resp.StatusCode))
	}
	if resp.ContentLength > limit {
		return nil, fail("budget_exceeded", "portal response exceeds download budget")
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fail("fetch_failed", "incomplete portal response")
	}
	if int64(len(b)) > limit {
		return nil, fail("budget_exceeded", "portal response exceeds download budget")
	}
	return b, nil
}
