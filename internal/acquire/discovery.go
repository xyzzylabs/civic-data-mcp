package acquire

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
)

type Search struct {
	City   string `json:"city,omitempty" jsonschema:"City name or slug from list_cities. Defaults to the first pack (Barcelona for the built-in collection)."`
	Year   string `json:"edition_year,omitempty" jsonschema:"Exact start year of a publisher edition, e.g. 2024 for school year 2024/25."`
	Query  string `json:"query,omitempty" jsonschema:"Source key, dataset ID, file, title or alias. Empty lists the active pack."`
	Month  string `json:"month,omitempty" jsonschema:"Exact monthly editions only, YYYY-MM"`
	Limit  int    `json:"limit,omitempty"`
	Cursor string `json:"cursor,omitempty"`
}
type Inventory struct {
	City     string  `json:"city"`
	Timezone string  `json:"timezone"`
	Total    int     `json:"total"`
	Matches  []Entry `json:"matches"`
	Next     string  `json:"next_cursor,omitempty"`
}
type Entry struct {
	Edition    string `json:"edition_year,omitempty"`
	Key        string `json:"source_key"`
	DatasetID  string `json:"dataset_id"`
	Title      string `json:"title"`
	Publisher  string `json:"publisher"`
	Month      string `json:"month,omitempty"`
	File       string `json:"file"`
	URL        string `json:"url"`
	AccessDate string `json:"pin_date"`
	Pin        string `json:"expected_sha256"`
	PinID      string `json:"pinned_snapshot_id,omitempty"`
	Revisions  int    `json:"installed_versions"`
}

func (a Engine) Discover(root string, q Search) (Inventory, error) {
	if q.City != "" {
		slug := catalog.CitySlug(q.City)
		p, ok := a.selectCity(slug)
		if !ok {
			return Inventory{}, fail("unknown_city", "select a configured city from list_cities")
		}
		a.Pack = p
	}
	if _, err := time.Parse("2006", q.Year); q.Year != "" && (err != nil || q.Month != "") {
		return Inventory{}, fail("invalid_request", "expected an edition_year or a month")
	}
	out := Inventory{City: a.Pack.City, Timezone: a.Pack.Timezone, Matches: []Entry{}}
	if q.Limit == 0 {
		q.Limit = 10
	}
	query := catalog.Normalize(q.Query)
	if q.Limit < 1 || q.Limit > 20 || q.Query != "" && query == "" {
		return out, fail("invalid_request", "invalid query or page size")
	}
	if _, err := time.Parse("2006-01", q.Month); q.Month != "" && err != nil {
		return out, fail("invalid_request", "expected YYYY-MM")
	}
	local, err := snapshot.List(root)
	if err != nil {
		return out, err
	}
	ru := catalog.PlanningAliases("ru")
	en, ca, es := catalog.PlanningAliases("en"), catalog.PlanningAliases("ca"), catalog.PlanningAliases("es")
	for _, s := range a.Pack.Sources {
		if q.Year != "" && (s.Profile == nil || s.Profile.Edition != q.Year) {
			continue
		}
		if q.Month != "" && q.Month != s.Month {
			continue
		}
		title, publisher := "", s.Publisher
		terms := []string{s.Key, s.DatasetID, s.Input.File}
		if s.Profile != nil {
			title = s.Profile.Title
			terms = append(terms, catalog.ProfileTerms(s.DatasetID, s.Profile, "")...)
		} else {
			publisher = catalog.PublisherFor(s.DatasetID)
			if names := en[s.DatasetID]; len(names) >= 3 {
				title = names[2]
			}
			for _, names := range [][]string{en[s.DatasetID], es[s.DatasetID], ca[s.DatasetID], ru[s.DatasetID]} {
				terms = append(terms, names...)
			}
		}
		terms = append(terms, title, publisher)
		if !slices.ContainsFunc(terms, func(t string) bool { return strings.Contains(catalog.Normalize(t), query) }) {
			continue
		}
		entry := Entry{Key: s.Key, DatasetID: s.DatasetID, Month: s.Month, File: s.Input.File, URL: s.Input.URL, Title: title, Publisher: publisher, Pin: s.Input.SHA256, AccessDate: s.AccessDate}
		if s.Profile != nil {
			entry.Edition = s.Profile.Edition
		}
		for _, snap := range versions(local, s) {
			entry.Revisions++
			if entry.PinID == "" && snap.Source.Input.SHA256 == s.Input.SHA256 {
				entry.PinID = snap.ID
			}
		}
		out.Matches = append(out.Matches, entry)
	}
	out.Total = len(out.Matches)
	cursor := q.Cursor
	q.Cursor = ""
	b, _ := json.Marshal([]any{q, out})
	token := func(i int) string { k := strconv.Itoa(i); return k + "." + snapshot.Hash(append(b, k...)) }
	offset := 0
	if cursor != "" {
		part, _, _ := strings.Cut(cursor, ".")
		offset, err = strconv.Atoi(part)
		if err != nil || offset <= 0 || offset >= out.Total || offset%q.Limit != 0 || cursor != token(offset) {
			return out, fail("invalid_request", "invalid or stale discovery cursor")
		}
	}
	end := min(out.Total, offset+q.Limit)
	if end < out.Total {
		out.Next = token(end)
	}
	out.Matches = out.Matches[offset:end]
	return out, nil
}

type PortalRequest struct {
	Query  string `json:"query" jsonschema:"Public keywords sent to the Barcelona CKAN catalogue. Do not send sensitive information."`
	Limit  int    `json:"limit,omitempty"`
	Offset int    `json:"offset,omitempty"`
}
type PortalResult struct {
	URL        string    `json:"url"`
	AccessDate string    `json:"access_date"`
	SHA256     string    `json:"sha256"`
	Total      int       `json:"total"`
	Matches    []Package `json:"matches"`
}
type Package struct {
	DatasetID     string   `json:"dataset_id"`
	Name          string   `json:"name"`
	Title         string   `json:"title"`
	ResourceCount int      `json:"resource_count"`
	SourceKeys    []string `json:"source_keys" jsonschema:"Reviewed resources only. Other results are metadata only."`
}

func (a Engine) Portal(ctx context.Context, _ string, q PortalRequest) (PortalResult, error) {
	out := PortalResult{Matches: []Package{}}
	if q.Limit == 0 {
		q.Limit = 5
	}
	if strings.TrimSpace(q.Query) == "" || q.Limit < 1 || q.Limit > 20 || q.Offset < 0 || q.Offset > 10000 {
		return out, fail("invalid_request", "expected public keywords, offset 0..10000, limit 1..20")
	}
	params := url.Values{"q": {q.Query}, "rows": {strconv.Itoa(q.Limit)}, "start": {strconv.Itoa(q.Offset)}}
	var b bytes.Buffer
	final, err := a.fetch(ctx, "https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_search?"+params.Encode(), &b, 8<<20)
	if err != nil {
		return out, err
	}
	var obj struct {
		Success bool
		Result  struct {
			Count   int
			Results []struct {
				ID, Name, Title string
				Resources       []struct{ ID string }
			}
		}
	}
	if json.Unmarshal(b.Bytes(), &obj) != nil || !obj.Success || obj.Result.Results == nil || len(obj.Result.Results) > q.Limit {
		return out, fail("schema_changed", "invalid CKAN response")
	}
	out.URL, out.AccessDate, out.SHA256, out.Total = final, time.Now().UTC().Format(time.DateOnly), snapshot.Hash(b.Bytes()), obj.Result.Count
	for _, d := range obj.Result.Results {
		if d.ID == "" || d.Name == "" || len(d.Title) > 2048 || len(d.ID)+len(d.Name) > 512 {
			return out, fail("schema_changed", "invalid CKAN record")
		}
		item := Package{DatasetID: d.ID, Name: d.Name, Title: d.Title, ResourceCount: len(d.Resources), SourceKeys: []string{}}
		for _, s := range a.Pack.Sources {
			if s.DatasetID != d.ID {
				continue
			}
			for _, r := range d.Resources {
				if r.ID != "" && strings.Contains(s.Input.URL, "/resource/"+r.ID+"/download") {
					item.SourceKeys = append(item.SourceKeys, s.Key)
					break
				}
			}
		}
		out.Matches = append(out.Matches, item)
	}
	return out, nil
}
