package press

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/publichttp"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

type Capture struct {
	LCCN      string `json:"lccn" jsonschema:"Historic Oregon Newspapers. sn83025138 Morning Oregonian or sn96088132 Estacada Progress."`
	IssueDate string `json:"issue_date" jsonschema:"Publication day, YYYY-MM-DD. This adapter only covers dates before 1930."`
	Page      int    `json:"page" jsonschema:"One-based page sequence within the issue."`
	Edition   int    `json:"edition,omitempty" jsonschema:"Publisher edition number. Default 1."`
	Expected  string `json:"expected_sha256,omitempty" jsonschema:"Optional pin on the publisher OCR text bytes."`
	DryRun    bool   `json:"dry_run,omitempty"`
}
type Preview struct {
	URL     string   `json:"url"`
	DryRun  bool     `json:"dry_run"`
	Receipt *Receipt `json:"receipt,omitempty"`
}

func (q Capture) source() (Source, error) {
	var name string
	switch q.LCCN {
	case "sn83025138":
		name = "Morning Oregonian"
	case "sn96088132":
		name = "Estacada Progress"
	default:
		return Source{}, invalid("unknown Oregon newspaper")
	}
	if !day(q.IssueDate) || q.IssueDate < "1800-01-01" || q.IssueDate >= "1930-01-01" || q.Edition < 0 || q.Edition > 20 || q.Page < 1 || q.Page > 200 || q.Expected != "" && !snapshot.DigestPattern.MatchString(q.Expected) {
		return Source{}, invalid("invalid newspaper day, edition, page or digest")
	}
	edition := fmt.Sprintf("ed-%d", max(1, q.Edition))
	record := fmt.Sprintf("https://oregonnews.uoregon.edu/lccn/%s/%s/%s/seq-%d/", q.LCCN, q.IssueDate, edition, q.Page)
	return Source{Newspaper: name, IssueDate: q.IssueDate, Edition: edition, SourceURL: record + "ocr.txt", RecordURL: record}, nil
}

func validOregon(e edition) bool {
	var q Capture
	var number int
	if _, err := fmt.Sscanf(e.Source.RecordURL, "https://oregonnews.uoregon.edu/lccn/sn%d/", &number); err != nil {
		return false
	}
	q.LCCN = fmt.Sprintf("sn%d", number)
	if _, err := fmt.Sscanf(e.Source.Edition, "ed-%d", &q.Edition); err != nil {
		return false
	}
	q.IssueDate, q.Page = e.Source.IssueDate, e.Pages[0].Number
	src, err := q.source()
	if err != nil {
		return false
	}
	s := e.Pages[0].Text
	src.AccessDate, src.SHA256 = e.Source.AccessDate, snapshot.Hash([]byte(s))
	return validPageText([]byte(s)) && src == e.Source && e.Bytes == len(s) && e.Version == "1" && e.FirstPage == 1
}

func validPageText(b []byte) bool {
	pages, err := textPages(b)
	if err != nil || len(pages) != 1 || strings.ContainsRune(string(b), '\f') {
		return false
	}
	s := strings.ToLower(strings.TrimSpace(pages[0].Text))
	for _, prefix := range []string{"page not found", "not found", "service unavailable", "service temporarily unavailable", "access denied", "internal server error", "too many requests", "error 40", "error 50", "403 forbidden", "404 not found", "bad gateway", "just a moment"} {
		if strings.HasPrefix(s, prefix) {
			return false
		}
	}
	return len(strings.Fields(s)) >= 12 && strings.Contains(s, "\n")
}

type reader func(context.Context, string, int64) ([]byte, error)

func capture(ctx context.Context, root string, q Capture, read reader) (Preview, error) {
	src, err := q.source()
	if err != nil {
		return Preview{}, err
	}
	out := Preview{URL: src.SourceURL, DryRun: q.DryRun}
	if q.DryRun {
		return out, nil
	}
	b, err := read(ctx, src.SourceURL, maxPage)
	if err != nil {
		if _, ok := err.(*publichttp.PortalLocation); ok {
			return Preview{}, fail("fetch_failed", "newspaper redirect refused")
		}
		return Preview{}, err
	}
	if len(b) > maxPage {
		return Preview{}, budget("publisher text exceeds 512 KiB")
	}
	src.SHA256 = snapshot.Hash(b)
	if q.Expected != "" && q.Expected != src.SHA256 {
		return Preview{}, fail("digest_mismatch", "publisher OCR changed")
	}
	if !validPageText(b) {
		return Preview{}, fail("invalid_capture", "expected one nonempty publisher OCR page")
	}
	src.AccessDate = time.Now().UTC().Format(time.DateOnly)
	// Keep verbatim UTF-8 bytes for replay of the publisher hash.
	e := edition{Schema: version, Origin: "oregon", Engine: "text", Version: "1", Source: src, Bytes: len(b), FirstPage: 1, Pages: []Page{{q.Page, string(b)}}}
	receipt, err := save(ctx, root, e)
	if err != nil {
		return Preview{}, err
	}
	out.Receipt = &receipt
	return out, nil
}

func CaptureTool() module.Tool {
	var mu sync.Mutex
	var next time.Time
	read := func(ctx context.Context, url string, n int64) ([]byte, error) {
		mu.Lock()
		when := next
		if now := time.Now(); when.Before(now) {
			when = now
		}
		next = when.Add(1500 * time.Millisecond)
		mu.Unlock()
		timer := time.NewTimer(time.Until(when))
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			return publichttp.ReadPortal(ctx, url, n)
		}
	}
	return contracts.Contextual("capture_newspaper", "Preview or save one public OCR text page from Historic Oregon Newspapers. Use dry_run first. No scans, redirects, retries or local OCR. Check the original page for transcription errors and rights.", func(ctx context.Context, root string, q Capture) (Preview, error) { return capture(ctx, root, q, read) }, func(_ string, s *jsonschema.Schema) {
		p := s.Properties
		p["lccn"].Enum = []any{"sn83025138", "sn96088132"}
		p["expected_sha256"].Pattern = snapshot.DigestPattern.String()
		p["issue_date"].Pattern = "^(18[0-9]{2}|19[0-2][0-9])-[0-9]{2}-[0-9]{2}$"
		one, maxPage, maxEdition := 1., 200., 20.
		p["page"].Minimum, p["page"].Maximum = &one, &maxPage
		p["edition"].Minimum, p["edition"].Maximum = &one, &maxEdition
	})
}
