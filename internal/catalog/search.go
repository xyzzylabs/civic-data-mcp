// Package catalog resolves a small set of multilingual aliases against
// publisher dataset IDs and local, operator-prepared snapshot manifests.
package catalog

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type Request struct {
	RoadClock string `json:"road_clock,omitempty" jsonschema:"Explicit Europe/Madrid assumption for unzoned traffic labels."`
	City      string `json:"city,omitempty" jsonschema:"Municipality name or slug. Omit to include all installed cities and the Barcelona catalogue."`
	Year      string `json:"edition_year,omitempty"`
	Query     string `json:"query" jsonschema:"Alias, publisher title, package name or dataset ID"`
	Language  string `json:"language" jsonschema:"Alias dictionary: en, es, ca or ru"`
	Publisher string `json:"publisher,omitempty" jsonschema:"Optional publisher filter, e.g. Ajuntament de Barcelona"`
	Month     string `json:"month,omitempty" jsonschema:"Restrict to prepared editions in YYYY-MM"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Entries per page, 1 to 20, default 10"`
	Cursor    string `json:"cursor,omitempty" jsonschema:"Continuation from the same search"`
}

type Result struct {
	Version    string  `json:"version"`
	Query      string  `json:"query"`
	Language   string  `json:"language"`
	Scope      string  `json:"scope"`
	Total      int     `json:"total" jsonschema:"Distinct matched datasets across all pages"`
	Ambiguous  bool    `json:"ambiguous" jsonschema:"Multiple dataset IDs match across all pages"`
	Matches    []Match `json:"matches"`
	NextCursor string  `json:"next_cursor"`
}

type Match struct {
	City               string    `json:"city"`
	DatasetID          string    `json:"dataset_id"`
	OriginalTitle      string    `json:"original_title"`
	OriginalName       string    `json:"original_name"`
	Publisher          string    `json:"publisher"`
	MetadataURL        string    `json:"metadata_url"`
	MetadataAccessDate string    `json:"metadata_access_date"`
	MatchReason        string    `json:"match_reason"`
	MatchedAlias       string    `json:"matched_alias"`
	EditionCount       int       `json:"edition_count" jsonschema:"Matching local editions across all pages, zero for metadata only"`
	Editions           []Edition `json:"editions"`
}

// Access describes the next native tool, without treating manifest presence as byte verification.
type Access struct {
	Namespace    string         `json:"namespace"`
	Tool         string         `json:"tool"`
	Arguments    map[string]any `json:"arguments,omitempty"`
	Requires     []string       `json:"requires,omitempty"`
	Scope        string         `json:"scope"`
	Clock        string         `json:"clock,omitempty"`
	Date         string         `json:"date,omitempty"`
	Municipality string         `json:"municipality_ine,omitempty"`
}
type Edition struct {
	Access           *Access `json:"access,omitempty"`
	EditionYear      string  `json:"edition_year,omitempty"`
	Parser           string  `json:"parser" jsonschema:"Source parser. native-ckan and native-socrata are metadata only."`
	Transform        string  `json:"transform"`
	SnapshotID       string  `json:"snapshot_id"`
	Month            string  `json:"month"`
	DistributionID   string  `json:"distribution_id"`
	File             string  `json:"file"`
	URL              string  `json:"url"`
	Catalogue        string  `json:"catalogue"`
	AccessDate       string  `json:"access_date"`
	SHA256           string  `json:"sha256"`
	ObservedFirstUTC string  `json:"observed_first_utc"`
	ObservedLastUTC  string  `json:"observed_last_utc"`
}

func invalid(message string) error { return &snapshot.Error{Code: "invalid_request", Message: message} }

func Search(root string, q Request) (Result, error) {
	return SearchWith(root, q, nil)
}

func SearchWith(root string, q Request, extra []Installed) (Result, error) {
	q.Language = strings.ToLower(strings.TrimSpace(q.Language))
	if !language(q.Language) {
		return Result{}, invalid("supported search languages are en, es, ca and ru")
	}
	if q.Limit == 0 {
		q.Limit = 10
	}
	if q.Limit < 1 || q.Limit > 20 {
		return Result{}, invalid("limit must be between 1 and 20")
	}
	if q.Month != "" {
		if _, err := time.Parse("2006-01", q.Month); err != nil {
			return Result{}, invalid("month must be YYYY-MM")
		}
	}
	if q.City != "" {
		q.City = CitySlug(q.City)
		if q.City == "" {
			return Result{}, invalid("invalid city")
		}
	}
	if _, err := time.Parse("2006", q.Year); q.Year != "" && (err != nil || q.Month != "") {
		return Result{}, invalid("expected edition_year or month")
	}
	query := normalize(q.Query)
	if query == "" {
		return Result{}, invalid("enter a dataset name or alias")
	}
	p := normalize(q.Publisher)
	if q.Publisher != "" && p == "" {
		return Result{}, invalid("invalid publisher")
	}
	manifests, err := snapshot.List(root)
	if err != nil {
		return Result{}, err
	}
	return page(q, extend(matches(query, p, q, manifests), q, query, p, extra))
}

func matches(query, p string, q Request, manifests []snapshot.Snapshot) []Match {
	var groups []Match
	// Directory traversal order must not affect metadata selection or cursors.
	slices.SortFunc(manifests, func(a, b snapshot.Snapshot) int { return cmp.Compare(a.ID, b.ID) })
	registered := configured()
	for i, d := range withLocal(registered, manifests, query, q.Month) {
		if (q.City != "" && q.City != "barcelona") || q.Year != "" || !d.accepts(p) {
			continue
		}
		reason, alias := d.match(query, q.Language)
		if reason == "" {
			continue
		}
		m := Match{
			City: "barcelona", DatasetID: d.ID, OriginalName: d.Name, OriginalTitle: d.Title, Publisher: d.Publisher,
			MetadataURL: d.URL, MetadataAccessDate: d.AccessDate,
			MatchReason: reason, MatchedAlias: alias, Editions: []Edition{},
		}
		for _, s := range manifests {
			src := s.Source
			if src.Input.Synthetic || src.DatasetID != d.ID || src.Publisher != m.Publisher || (q.Month != "" && q.Month != src.DeclaredMonth) {
				continue
			}
			if i >= len(registered) && reason == "original_name" && query != normalize(src.Input.File) {
				continue
			}
			m.Editions = append(m.Editions, Edition{
				Parser: src.Parser, Transform: src.Transform, SnapshotID: s.ID, Month: src.DeclaredMonth, DistributionID: src.DistributionID,
				File: src.Input.File, URL: src.Input.URL, Catalogue: src.Input.Catalogue, AccessDate: src.AccessDate,
				SHA256: src.Input.SHA256, ObservedFirstUTC: src.ObservedFirstUTC, ObservedLastUTC: src.ObservedLastUTC,
			})
		}
		m.EditionCount = len(m.Editions)
		if q.Month != "" && m.EditionCount == 0 {
			continue
		}
		slices.SortFunc(m.Editions, func(a, b Edition) int {
			return cmp.Or(cmp.Compare(b.Month, a.Month), cmp.Compare(a.SnapshotID, b.SnapshotID))
		})
		groups = append(groups, m)
	}
	// Generic editions keep their original, operator-reviewed search vocabulary
	// even when opened with a different pack or restored from a bundle.
	byID := map[string]int{}
	for _, snap := range manifests {
		m := snap.Source
		pr := m.Profile
		if pr == nil || (q.City != "" && q.City != pr.City) || (q.Year != "" && q.Year != pr.Edition) || m.Input.Synthetic || (p != "" && p != normalize(m.Publisher)) || (q.Month != "" && q.Month != m.DeclaredMonth) {
			continue
		}
		reason, alias := "", ""
		for _, name := range ProfileTerms(m.DatasetID, pr, q.Language) {
			if normalize(name) == query {
				reason, alias = "alias", name
				break
			}
		}
		switch query {
		case normalize(m.DatasetID):
			reason, alias = "dataset_id", m.DatasetID
		case normalize(pr.Title):
			reason, alias = "original_title", pr.Title
		}
		if reason == "" {
			continue
		}
		key := m.DatasetID + "\x00" + m.Publisher
		i, found := byID[key]
		if !found {
			i = len(groups)
			byID[key] = i
			groups = append(groups, Match{City: pr.City, DatasetID: m.DatasetID, OriginalName: m.DatasetID, OriginalTitle: pr.Title, Publisher: m.Publisher, MetadataURL: m.Input.Catalogue, MetadataAccessDate: m.AccessDate, MatchReason: reason, MatchedAlias: alias})
		}
		g := &groups[i]
		g.Editions = append(g.Editions, Edition{EditionYear: pr.Edition, Parser: m.Parser, Transform: m.Transform, SnapshotID: snap.ID, Month: m.DeclaredMonth, DistributionID: m.DistributionID, File: m.Input.File, URL: m.Input.URL, Catalogue: m.Input.Catalogue, AccessDate: m.AccessDate, SHA256: m.Input.SHA256, ObservedFirstUTC: m.ObservedFirstUTC, ObservedLastUTC: m.ObservedLastUTC})
		g.EditionCount++
	}
	for _, i := range byID {
		slices.SortFunc(groups[i].Editions, func(a, b Edition) int {
			return cmp.Or(cmp.Compare(b.EditionYear, a.EditionYear), cmp.Compare(b.Month, a.Month), cmp.Compare(a.SnapshotID, b.SnapshotID))
		})
	}
	return groups
}

// Count one entry per matching edition and one per metadata-only match.
// Apply the page budget after dataset and period selection. Bind each cursor
// to the complete filtered result to detect changes between requests.
func page(q Request, groups []Match) (Result, error) {
	result := Result{
		Version: "search_datasets/v1", Query: q.Query, Language: q.Language,
		Scope: "Registered datasets, local packs and mobility stores. Readers verify the original bytes. Access requirements must be resolved before use.",
		Total: len(groups), Ambiguous: len(groups) > 1, Matches: []Match{},
	}
	total := 0
	for _, m := range groups {
		total += max(1, m.EditionCount)
	}
	cursor := q.Cursor
	q.Cursor = ""
	fingerprint, err := json.Marshal(struct {
		Request Request
		Matches []Match
	}{q, groups})
	if err != nil {
		return Result{}, invalid("cannot encode search state")
	}
	scope := snapshot.Hash(fingerprint)
	tokenFor := func(i int) string {
		n := strconv.Itoa(i)
		return n + "." + snapshot.Hash([]byte(scope+"."+n))
	}
	offset := 0
	if cursor != "" {
		prefix, _, _ := strings.Cut(cursor, ".")
		offset, err = strconv.Atoi(prefix)
		if err != nil || offset <= 0 || offset >= total || offset%q.Limit != 0 || cursor != tokenFor(offset) {
			return Result{}, invalid("invalid or stale search cursor")
		}
	}
	end := min(total, offset+q.Limit)
	pos := 0
	for _, m := range groups {
		next := pos + max(1, m.EditionCount)
		if offset < next && pos < end {
			if m.EditionCount > 0 {
				m.Editions = m.Editions[max(0, offset-pos):min(m.EditionCount, end-pos)]
			}
			result.Matches = append(result.Matches, m)
		}
		pos = next
	}
	if end < total {
		result.NextCursor = tokenFor(end)
	}
	return result, nil
}
