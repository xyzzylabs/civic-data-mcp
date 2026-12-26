package press

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/publichttp"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

const uabBase = "https://ddd.uab.cat/pub/"
const uabManifestLimit = 128 << 10

// These are the reviewed DDD records marked Public Domain Mark. The interval
// bounds limit accepted publication dates, without implying complete holdings.
var uabTitles = map[string]struct {
	title, record, first, last string
}{
	"borinot":       {"El Borinot", "39765", "1923-11-29", "1927-06-02"},
	"excursionista": {"L'Excursionista", "73680", "1878-11-30", "1891-01-31"},
	"teareg":        {"Lo Teatro Regional", "68116", "1892-02-06", "1901-01-26"},
}

type uabRequest struct {
	Series []string `json:"series" jsonschema:"One to three different DDD series codes. borinot (El Borinot), excursionista (L'Excursionista), teareg (Lo Teatro Regional)."`
	From   string   `json:"from,omitempty" jsonschema:"First issue date (inclusive ISO day)."`
	Until  string   `json:"until,omitempty" jsonschema:"Last issue date (inclusive ISO day)."`
	Offset int      `json:"offset,omitempty"`
	Limit  int      `json:"limit,omitempty" jsonschema:"Maximum issues returned, default 5 and maximum 20."`
	DryRun bool     `json:"dry_run,omitempty" jsonschema:"Preview the manifest URLs without requests."`
}

// UABIssue binds one PDF filename and its publisher digest to a series and issue.
type UABIssue struct {
	File      string `json:"file"`
	SHA256    string `json:"sha256"`
	Newspaper string `json:"newspaper"`
	IssueDate string `json:"issue_date"`
	Edition   string `json:"edition"`
	SourceURL string `json:"source_url"`
	RecordURL string `json:"record_url"`
}

type uabManifest struct {
	Series     string `json:"series"`
	URL        string `json:"url"`
	RecordURL  string `json:"record_url"`
	SHA256     string `json:"sha256,omitempty"`
	AccessDate string `json:"access_date,omitempty"`
	Issues     int    `json:"issues"`
	Skipped    int    `json:"skipped"`
}

type uabResults struct {
	DryRun    bool          `json:"dry_run"`
	Manifests []uabManifest `json:"manifests"`
	Rows      []UABIssue    `json:"rows"`
	Total     int           `json:"total"`
	Skipped   int           `json:"skipped"`
	Next      *int          `json:"next_offset,omitempty"`
	Note      string        `json:"note"`
}

var uabFile = regexp.MustCompile(`^([a-z]+)_a([0-9]{4})m([1-9][0-9]?)d([1-9][0-9]?)([vy][1-9][0-9]?)?n([1-9][0-9]{0,3})(@bnc)?\.pdf$`)

// parseUABIssue validates the naming convention. Only the publisher manifest
// establishes membership. A locally supplied pin still requires a byte check.
func parseUABIssue(file, sha256 string) (UABIssue, bool) {
	if len(file) > 96 || !snapshot.DigestPattern.MatchString(sha256) {
		return UABIssue{}, false
	}
	m := uabFile.FindStringSubmatch(file)
	if m == nil {
		return UABIssue{}, false
	}
	series := m[1]
	title, ok := uabTitles[series]
	if !ok {
		return UABIssue{}, false
	}
	year, _ := strconv.Atoi(m[2])
	month, _ := strconv.Atoi(m[3])
	d, _ := strconv.Atoi(m[4])
	date := fmt.Sprintf("%04d-%02d-%02d", year, month, d)
	if !day(date) || date < title.first || date > title.last {
		return UABIssue{}, false
	}
	// In these two series the volume changes on the new calendar year.
	volume, suffix := "", ""
	switch series {
	case "borinot":
		volume = "v" + strconv.Itoa(year-1922)
	case "excursionista":
		volume, suffix = "y"+strconv.Itoa(year-1877), "@bnc"
	}
	if m[5] != volume || m[7] != suffix {
		return UABIssue{}, false
	}
	return UABIssue{
		File: file, SHA256: sha256, Newspaper: title.title, IssueDate: date, Edition: m[6],
		SourceURL: uabBase + series + "/" + file, RecordURL: "https://ddd.uab.cat/record/" + title.record,
	}, true
}

// Only well-formed checksum rows from this specific series are accepted.
// Supplements, indexes and impossible calendar dates are counted separately.
func parseUABManifest(series string, raw []byte) ([]UABIssue, int, error) {
	if len(raw) > uabManifestLimit {
		return nil, 0, budget("UAB manifest exceeds 128 KiB")
	}
	seen := map[string]bool{}
	skipped := 0
	var issues []UABIssue
	for line := range bytes.Lines(raw) {
		row := strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r")
		sha, file, ok := strings.Cut(row, "  ")
		if !ok || !snapshot.DigestPattern.MatchString(sha) || !strings.HasPrefix(file, series+"_a") || !strings.HasSuffix(file, ".pdf") || strings.ContainsAny(file, "/\\ \t") || !label(file, 96) || seen[file] {
			return nil, 0, fail("invalid_capture", "invalid or duplicate UAB checksum entry")
		}
		seen[file] = true
		issue, ok := parseUABIssue(file, sha)
		if !ok {
			skipped++
			continue
		}
		issues = append(issues, issue)
	}
	if len(issues) == 0 {
		return nil, 0, fail("invalid_capture", "no dated issues in UAB manifest")
	}
	return issues, skipped, nil
}

func searchUAB(ctx context.Context, q uabRequest, read reader) (uabResults, error) {
	if q.Limit == 0 {
		q.Limit = 5
	}
	if q.Limit < 1 || q.Limit > 20 || q.Offset < 0 || len(q.Series) < 1 || len(q.Series) > len(uabTitles) || q.From != "" && !day(q.From) || q.Until != "" && (!day(q.Until) || q.Until < q.From) {
		return uabResults{}, invalid("expected UAB series, ordered ISO issue days and valid pagination")
	}
	out := uabResults{DryRun: q.DryRun, Rows: []UABIssue{}, Note: "Publisher checksums for dated issues only. Total counts issues in the requested period. Skipped counts unrecognized files across all requested manifests, including supplements, indexes and invalid dates. Check the original record and rights. Neither PDF availability nor searchable text has been checked."}
	for i, series := range q.Series {
		title, ok := uabTitles[series]
		if !ok || slices.Contains(q.Series[:i], series) {
			return uabResults{}, invalid("unknown or repeated UAB series")
		}
		out.Manifests = append(out.Manifests, uabManifest{
			Series: series, URL: uabBase + series + "/" + series + ".sha256", RecordURL: "https://ddd.uab.cat/record/" + title.record,
		})
	}
	if q.DryRun {
		return out, nil
	}
	for i := range out.Manifests {
		if err := ctx.Err(); err != nil {
			return uabResults{}, err
		}
		m := &out.Manifests[i]
		raw, err := read(ctx, m.URL, uabManifestLimit)
		if err != nil {
			return uabResults{}, err
		}
		issues, skip, err := parseUABManifest(m.Series, raw)
		if err != nil {
			return uabResults{}, err
		}
		m.SHA256, m.AccessDate = snapshot.Hash(raw), time.Now().UTC().Format(time.DateOnly)
		m.Issues, m.Skipped = len(issues), skip
		out.Skipped += skip
		for _, issue := range issues {
			if issue.IssueDate >= q.From && (q.Until == "" || issue.IssueDate <= q.Until) {
				out.Rows = append(out.Rows, issue)
			}
		}
	}
	slices.SortFunc(out.Rows, func(a, b UABIssue) int {
		return cmp.Or(strings.Compare(a.IssueDate, b.IssueDate), strings.Compare(a.File, b.File))
	})
	out.Total = len(out.Rows)
	start := min(q.Offset, out.Total)
	end := min(start+q.Limit, out.Total)
	out.Rows = out.Rows[start:end]
	if end < out.Total {
		out.Next = &end
	}
	return out, nil
}

// Share the DDD host delay across MCP clients and acquisition in this process.
// Serializing access also prevents a queued cancellation from consuming a slot.
var uabSlot = make(chan struct{}, 1)
var uabNext time.Time

func readUAB(ctx context.Context, url string, max int64) ([]byte, error) {
	select {
	case uabSlot <- struct{}{}:
		defer func() { <-uabSlot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if delay := time.Until(uabNext); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	uabNext = time.Now().Add(2 * time.Second)
	b, err := publichttp.ReadPortal(ctx, url, max)
	if _, redirect := err.(*publichttp.PortalLocation); redirect {
		return nil, fail("fetch_failed", "UAB redirect refused")
	}
	return b, err
}

func UABTool() module.Tool {
	return contracts.Contextual("search_uab_press", "List dated Catalan periodical issues and PDF checksums in selected UAB manifests. Use dry_run first. Reads up to three public manifests, without downloading PDFs, running OCR or changing the store.", func(ctx context.Context, _ string, q uabRequest) (uabResults, error) {
		return searchUAB(ctx, q, readUAB)
	}, func(_ string, s *jsonschema.Schema) {
		p := s.Properties
		series := p["series"]
		one, n := 1, len(uabTitles)
		series.Type, series.Types, series.MinItems, series.MaxItems, series.UniqueItems = "array", nil, &one, &n, true
		series.Items.Enum = []any{"borinot", "excursionista", "teareg"}
		for _, k := range []string{"from", "until"} {
			p[k].Pattern = "^[0-9]{4}-[0-9]{2}-[0-9]{2}$"
		}
		zero := 0.
		p["offset"].Minimum = &zero
	})
}
