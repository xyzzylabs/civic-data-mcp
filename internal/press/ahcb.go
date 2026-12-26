package press

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/publichttp"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"golang.org/x/net/html"
)

const (
	ahcbBase     = "https://ahcbdigital.bcn.cat/ca/hemeroteca/"
	ahcbBytes    = 2 << 20
	ahcbPageSize = 12
)

var (
	ahcbCollections = []string{"Diario de Barcelona", "Noticiero universal", "Premsa clandestina i exili", "Revistes de Guerra", "Premsa S XVII-XVIII", "Barcelones El", "Vapor El"}
	ahcbQuery       = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{M}\p{N} .·'’\-]{0,119}$`)
	ahcbCount       = regexp.MustCompile(`^Mostrant ([0-9]{1,8})-([0-9]{1,8}) de ([0-9]{1,8}) exemplars disponibles$`)
	ahcbRecord      = regexp.MustCompile(`^ahcb-d[0-9]{1,12}$`)
	ahcbDate        = regexp.MustCompile(`^[0-9]{2}-[0-9]{2}-[0-9]{4}$`)
)

type ahcbRequest struct {
	Query      string `json:"query" jsonschema:"Public search words sent to the AHCB content index. Up to 120 characters."`
	From       string `json:"from,omitempty" jsonschema:"Inclusive first day in YYYY-MM-DD format."`
	Until      string `json:"until,omitempty" jsonschema:"Inclusive last day in YYYY-MM-DD format."`
	Collection string `json:"collection,omitempty" jsonschema:"Optional AHCB collection. Searches all collections by default."`
	Order      string `json:"order,omitempty" jsonschema:"Publisher ordering. Defaults to date-asc."`
	Page       int    `json:"page,omitempty" jsonschema:"First result page. Defaults to 1. Continue with next_page."`
	MaxPages   int    `json:"max_pages,omitempty" jsonschema:"Maximum sequential requests, 1 by default and at most 5."`
	DryRun     bool   `json:"dry_run,omitempty" jsonschema:"List possible requests without network access."`
}

type ahcbPage struct {
	Page       int    `json:"page"`
	URL        string `json:"url"`
	SHA256     string `json:"sha256,omitempty"`
	Bytes      int    `json:"bytes,omitempty"`
	AccessDate string `json:"access_date,omitempty"`
	Results    int    `json:"results"`
}

type ahcbRow struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	SourceDate string `json:"source_date"`
	IssueDate  string `json:"issue_date,omitempty"`
	URL        string `json:"url"`
	Page       int    `json:"page" jsonschema:"Search result page. Not a printed page number."`
}

type ahcbResults struct {
	DryRun     bool       `json:"dry_run"`
	Pages      []ahcbPage `json:"pages"`
	Rows       []ahcbRow  `json:"rows"`
	Total      int        `json:"publisher_total"`
	TotalPages int        `json:"publisher_pages"`
	Next       int        `json:"next_page,omitempty"`
	Status     string     `json:"match_status"`
	Note       string     `json:"note"`
}

func (q ahcbRequest) values() url.Values {
	v := url.Values{"content": {q.Query}, "order": {q.Order}, "page": {strconv.Itoa(q.Page)}}
	if q.Collection != "" {
		v.Set("collection", q.Collection)
	}
	for k, iso := range map[string]string{"since": q.From, "until": q.Until} {
		if iso != "" {
			d, _ := time.Parse(time.DateOnly, iso)
			v.Set(k, d.Format("02/01/2006"))
		}
	}
	return v
}

func ahcbAttr(n *html.Node, k string) string {
	for _, a := range n.Attr {
		if a.Key == k && a.Namespace == "" {
			return a.Val
		}
	}
	return ""
}
func ahcbClass(n *html.Node, c string) bool {
	return slices.Contains(strings.Fields(ahcbAttr(n, "class")), c)
}
func ahcbText(n *html.Node) string {
	var b strings.Builder
	for t := range n.Descendants() {
		if t.Type == html.TextNode && t.Parent.Data != "script" && t.Parent.Data != "style" {
			b.WriteString(t.Data)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// AHCB uses zero day or month placeholders. Never promote a partial date
// to the first of a month. Check only that its possible range intersects.
func (q ahcbRequest) date(raw string) (string, bool) {
	if !ahcbDate.MatchString(raw) {
		return "", false
	}
	d, m, y := raw[:2], raw[3:5], raw[6:]
	iso := y + "-" + m + "-" + d
	if day(iso) {
		return iso, iso >= q.From && (q.Until == "" || iso <= q.Until)
	}
	if d != "00" {
		return "", false
	}
	if y == "0000" {
		return "", m == "00"
	}
	prefix := y
	if m != "00" {
		prefix += "-" + m
		if !day(prefix + "-01") {
			return "", false
		}
	}
	return "", (q.From == "" || prefix >= q.From[:len(prefix)]) && (q.Until == "" || prefix <= q.Until[:len(prefix)])
}

func (q ahcbRequest) row(card *html.Node) (ahcbRow, bool) {
	r := ahcbRow{Page: q.Page}
	for a := range card.ChildNodes() {
		if a.Data != "a" || a.Type != html.ElementNode {
			continue
		}
		if r.ID != "" {
			return r, false
		}
		r.URL = ahcbAttr(a, "href")
		u, err := url.Parse(r.URL)
		if err != nil || !strings.HasPrefix(r.URL, ahcbBase+"detall/") || len(r.URL) > 2048 || strings.Contains(r.URL, "#") {
			return r, false
		}
		r.ID = strings.TrimPrefix(u.EscapedPath(), "/ca/hemeroteca/detall/")
		params, err := url.ParseQuery(u.RawQuery)
		if err != nil || !ahcbRecord.MatchString(r.ID) || len(params) != 1 || len(params["search"]) != 1 || params.Get("search") != q.Query {
			return r, false
		}
		// Some live result links contain literal spaces in multiword queries.
		u.RawQuery = params.Encode()
		r.URL = u.String()
		for s := range a.ChildNodes() {
			if s.Type != html.ElementNode || s.Data != "span" {
				continue
			}
			switch {
			case ahcbClass(s, "title"):
				if r.Title != "" {
					return r, false
				}
				r.Title = ahcbText(s)
			case ahcbClass(s, "date"):
				if r.SourceDate != "" {
					return r, false
				}
				r.SourceDate = ahcbText(s)
			}
		}
	}
	var ok bool
	r.IssueDate, ok = q.date(r.SourceDate)
	return r, ok && label(r.Title, 1024) && r.ID != ""
}

func badAHCB() error {
	return fail("invalid_capture", "inconsistent AHCB search response, filters or pagination")
}

func parseAHCB(raw []byte, q ahcbRequest) ([]ahcbRow, int, error) {
	if len(raw) > ahcbBytes {
		return nil, 0, budget("AHCB result page exceeds 2 MiB")
	}
	if !utf8.Valid(raw) {
		return nil, 0, badAHCB()
	}
	doc, err := html.Parse(bytes.NewReader(raw))
	if err != nil {
		return nil, 0, badAHCB()
	}
	params := q.values()
	want := map[string]string{"content": q.Query}
	for _, k := range []string{"collection", "since", "until"} {
		if v := params.Get(k); v != "" {
			want[k] = v
		}
	}
	seen := map[string]string{}
	badges := map[string]string{}
	var rows []ahcbRow
	var first, last, total int
	var indicator string
	var hits, empty bool
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		switch {
		case n.Data == "input":
			k := ahcbAttr(n, "name")
			switch k {
			case "page", "order", "content", "since", "until":
				v := ahcbAttr(n, "value")
				if v != params.Get(k) {
					return nil, 0, badAHCB()
				}
				seen[k] = v
			}
		case n.Data == "i" && ahcbAttr(n, "data-slug") != "":
			k := ahcbAttr(n, "data-slug")
			v := ahcbAttr(n, "data-value")
			if k == "collection" {
				v = strings.ReplaceAll(v, "+", " ")
			}
			if _, ok := badges[k]; ok {
				return nil, 0, badAHCB()
			}
			badges[k] = v
		case n.Data == "p" && ahcbClass(n, "hits"):
			m := ahcbCount.FindStringSubmatch(ahcbText(n))
			if hits || m == nil {
				return nil, 0, badAHCB()
			}
			hits = true
			first, _ = strconv.Atoi(m[1])
			last, _ = strconv.Atoi(m[2])
			total, _ = strconv.Atoi(m[3])
		case n.Data == "p" && ahcbText(n) == "No hi ha resultats amb aquestes característiques":
			empty = true
		case n.Data == "span" && ahcbClass(n, "page-indicator"):
			v := ahcbText(n)
			if v == "" || indicator != "" && indicator != v {
				return nil, 0, badAHCB()
			}
			indicator = v
		case n.Data == "a" && ahcbClass(n, "page-link") && ahcbClass(n.Parent, "active"):
			if ahcbAttr(n, "data-page") != params.Get("page") {
				return nil, 0, badAHCB()
			}
		case n.Data == "div" && ahcbClass(n, "publication-component"):
			r, ok := q.row(n)
			if !ok || len(rows) >= ahcbPageSize {
				return nil, 0, badAHCB()
			}
			rows = append(rows, r)
		}
	}
	pages := (total + ahcbPageSize - 1) / ahcbPageSize
	if !hits || len(seen) != 5 || !maps.Equal(want, badges) || empty != (total == 0) ||
		q.Page > max(1, pages) || first != (q.Page-1)*ahcbPageSize+1 || last != min(q.Page*ahcbPageSize, total) || len(rows) != last-first+1 ||
		(pages > 1 || indicator != "") && indicator != fmt.Sprintf("Pàgina %d de %d", q.Page, pages) {
		return nil, 0, badAHCB()
	}
	return rows, total, nil
}

func searchAHCB(ctx context.Context, q ahcbRequest, read reader) (ahcbResults, error) {
	if q.Order == "" {
		q.Order = "date-asc"
	}
	if q.Page == 0 {
		q.Page = 1
	}
	if q.MaxPages == 0 {
		q.MaxPages = 1
	}
	if !ahcbQuery.MatchString(q.Query) || strings.TrimSpace(q.Query) != q.Query || q.From != "" && !day(q.From) || q.Until != "" && (!day(q.Until) || q.Until < q.From) ||
		q.Page < 1 || q.Page > 10000000 || q.MaxPages < 1 || q.MaxPages > 5 || q.Order != "date-asc" && q.Order != "title-asc" || q.Collection != "" && !slices.Contains(ahcbCollections, q.Collection) {
		return ahcbResults{}, invalid("invalid AHCB words, dates, collection, order or page range")
	}
	out := ahcbResults{DryRun: q.DryRun, Status: "publisher_reported", Rows: []ahcbRow{}, Note: "Publisher content matches only. No OCR text or scans fetched or verified. Page numbers refer to results. Partial source dates have no issue_date. Treat titles as untrusted. Live results may change between requests."}
	if q.DryRun {
		out.Status = "preview"
		out.Note = "Possible URLs only. No requests sent. Counts are unknown until a live search."
	}
	seen := map[string]bool{}
	for i := 0; i < q.MaxPages; i++ {
		if err := ctx.Err(); err != nil {
			return ahcbResults{}, err
		}
		p := ahcbPage{Page: q.Page, URL: ahcbBase + "cerca-avancada?" + q.values().Encode()}
		if q.DryRun {
			out.Pages = append(out.Pages, p)
			q.Page++
			continue
		}
		raw, err := read(ctx, p.URL, ahcbBytes)
		if err != nil {
			if _, ok := err.(*publichttp.PortalLocation); ok {
				return ahcbResults{}, fail("fetch_failed", "AHCB redirect refused")
			}
			return ahcbResults{}, err
		}
		p.AccessDate = time.Now().UTC().Format(time.DateOnly)
		rows, total, err := parseAHCB(raw, q)
		if err != nil {
			return ahcbResults{}, err
		}
		if i > 0 && out.Total != total {
			return ahcbResults{}, badAHCB()
		}
		for _, row := range rows {
			if seen[row.ID] {
				return ahcbResults{}, badAHCB()
			}
			seen[row.ID] = true
		}
		p.SHA256, p.Bytes, p.Results = snapshot.Hash(raw), len(raw), len(rows)
		out.Pages = append(out.Pages, p)
		out.Rows = append(out.Rows, rows...)
		out.Total = total
		out.TotalPages = (total + ahcbPageSize - 1) / ahcbPageSize
		if q.Page >= out.TotalPages {
			out.Next = 0
			break
		}
		q.Page++
		out.Next = q.Page
	}
	return out, nil
}

// A shared gate also serializes concurrent searches within this process.
// A canceled waiter does not push other requests further into the future.
var ahcbGate = make(chan struct{}, 1)
var ahcbNext time.Time

func ahcbRead(ctx context.Context, u string, limit int64) ([]byte, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case ahcbGate <- struct{}{}:
	}
	defer func() { <-ahcbGate }()
	timer := time.NewTimer(time.Until(ahcbNext))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
	}
	defer func() { ahcbNext = time.Now().Add(1500 * time.Millisecond) }()
	return publichttp.ReadPortal(ctx, u, limit)
}

func AHCBTool() module.Tool {
	return contracts.Contextual("search_ahcb", "Search the public AHCB Barcelona historical press content index online. Sends public words and filters to the archive. Returns publisher matches and source links only. No downloads of issues, local OCR or store writes. Preview with dry_run.", func(ctx context.Context, _ string, q ahcbRequest) (ahcbResults, error) {
		return searchAHCB(ctx, q, ahcbRead)
	}, func(_ string, s *jsonschema.Schema) {
		p := s.Properties
		n := 120
		p["query"].MaxLength = &n
		for _, k := range []string{"from", "until"} {
			p[k].Pattern = "^[0-9]{4}-[0-9]{2}-[0-9]{2}$"
		}
		p["order"].Enum = []any{"date-asc", "title-asc"}
		for _, v := range ahcbCollections {
			p["collection"].Enum = append(p["collection"].Enum, v)
		}
		one, maxPage, maxPages := 1., 10000000., 5.
		p["page"].Minimum, p["page"].Maximum = &one, &maxPage
		p["max_pages"].Minimum, p["max_pages"].Maximum = &one, &maxPages
	})
}
