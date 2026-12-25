// Package acquire separates opt-in acquisition from offline queries.
package acquire

import (
	"context"
	"io"
	"net/http"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/publichttp"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/packs"
)

func fail(code, detail string) error { return &snapshot.Error{Code: code, Message: detail} }

var client = func() *http.Client {
	c := publichttp.NewClient()
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 || !packs.ValidURL(req.URL.String()) || req.URL.Host != via[0].URL.Host {
			return http.ErrUseLastResponse
		}
		return nil
	}
	return c
}()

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
