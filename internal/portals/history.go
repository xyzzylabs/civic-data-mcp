package portals

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

// History reads are restricted to the exact resource and columns of a
// previously verified sample. Only the operator can choose a sampling order.
type HistoryQuery struct {
	PublisherPoint bool   `json:"publisher_point,omitempty"`
	ResourceID     string `json:"resource_id,omitempty"`
	Order          string `json:"order"`
	Offset         int    `json:"offset"`
	Limit          int    `json:"limit"`
}
type HistoryPage struct {
	Recovered int          `json:"recovered_coordinates,omitempty"`
	Query     HistoryQuery `json:"query"`
	Source    Source       `json:"source"`
	Total     *int         `json:"publisher_total,omitempty"`
	Rows      int          `json:"rows"`
}

const historyBodies = "portal-history-bodies"
const historyManifests = "portal-histories"

var historyField = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Two older city cleaning releases publish a (latitude,longitude) text
// pair instead of two scalar fields. Never guess axes from an arbitrary X/Y.
func legacyCleaning(q Request) bool {
	return q.Portal == "aoc" && q.DatasetID == "a912b129-7c87-4482-b0e5-c68ae875c64f" &&
		(q.ResourceID == "f8f5402e-3704-42f8-922e-69a0287c98cf" || q.ResourceID == "de8ecbc3-f3f8-4733-a438-2e1c3c9651ae") &&
		slices.Equal(q.Columns, []string{"Latitud", "Longitud", "DataIncidencia"})
}
func historyColumns(q Request) []string {
	if legacyCleaning(q) {
		return []string{"Coordenades", "Coordenades_ETRS89", "DataIncidencia"}
	}
	return q.Columns
}
func normalizeCleaning(row map[string]any) error {
	pair, _ := row["Coordenades"].(string)
	delete(row, "Coordenades")
	delete(row, "Coordenades_ETRS89")
	if pair == "" {
		row["Latitud"] = nil
		row["Longitud"] = nil
		return nil
	}
	if !strings.HasPrefix(pair, "(") || !strings.HasSuffix(pair, ")") {
		return fail("schema_changed", "invalid legacy coordinate pair")
	}
	a, b, ok := strings.Cut(pair[1:len(pair)-1], ",")
	if !ok || strings.Contains(b, ",") {
		return fail("schema_changed", "invalid legacy coordinate pair")
	}
	row["Latitud"] = strings.TrimSpace(a)
	row["Longitud"] = strings.TrimSpace(b)
	return nil
}
func publisherPoint(q Request) bool {
	return q.Portal == "generalitat" && q.DatasetID == "tasf-thgu" && slices.Equal(q.Columns, []string{"latitud", "longitud", "data"})
}
func validAirPoint(lat, lon any) bool {
	y, errY := strconv.ParseFloat(fmt.Sprint(lat), 64)
	x, errX := strconv.ParseFloat(fmt.Sprint(lon), 64)
	return errY == nil && errX == nil && x > 0 && x <= 4 && y >= 40 && y <= 43.5
}
func recoverAirPoint(row map[string]any) bool {
	p, _ := row["geocoded_column"].(map[string]any)
	delete(row, "geocoded_column")
	coords, _ := p["coordinates"].([]any)
	if validAirPoint(row["latitud"], row["longitud"]) || p["type"] != "Point" || len(coords) != 2 || !validAirPoint(coords[1], coords[0]) {
		return false
	}
	if crs, ok := p["crs"]; ok && !GeoJSONWGS84(crs) {
		return false
	}
	row["latitud"], row["longitud"] = coords[1], coords[0]
	return true
}
func historyURL(base Result, h HistoryQuery) (string, error) {
	bad := fail("invalid_request", "unsupported history page, field or resource")
	// Counts and alternative resources are only valid for an unfiltered prefix.
	if len(base.Sources) != 2 || base.Request.Offset != 0 || len(base.Request.Filters) != 0 || !base.More || h.Limit < 1 || h.Limit > 500 || h.Offset < 0 || h.Offset > 50000000 {
		return "", bad
	}
	q := base.Request
	if h.ResourceID != "" {
		if base.Mode != "ckan_datastore" || h.ResourceID == q.ResourceID || !ckanUUID.MatchString(h.ResourceID) || len(base.Datasets) != 1 || !slices.ContainsFunc(base.Datasets[0].Resources, func(r Resource) bool { return r.ID == h.ResourceID && r.Mode == "ckan_datastore" }) {
			return "", bad
		}
		q.ResourceID = h.ResourceID
	}
	if h.PublisherPoint && (!publisherPoint(q) || h.Order == "count") {
		return "", bad
	}
	if len(q.Columns) < 2 || len(q.Columns) > 6 {
		return "", bad
	}
	for i, f := range q.Columns {
		if !historyField.MatchString(f) || strings.EqualFold(f, "_id") || strings.EqualFold(f, "civic_row_id") || slices.Contains(q.Columns[:i], f) {
			return "", bad
		}
	}
	u, err := url.Parse(base.Sources[1].URL)
	if err != nil || !permitted(q.Portal, u.String()) || !expandedEndpoint(Seed{Portal: q.Portal, DatasetID: q.DatasetID, Route: base.Mode}, u.String()) {
		return "", bad
	}
	params := u.Query()
	offset, limit := strconv.Itoa(h.Offset), strconv.Itoa(h.Limit)
	if base.Mode == "diba_cido" {
		if h.Order != "source" {
			return "", bad
		}
		params.Set("page[limit]", limit)
		params.Set("page[offset]", offset)
		u.RawQuery = params.Encode()
		return u.String(), nil
	}
	if h.Order == "count" {
		if base.Mode != "socrata" || h.Offset != 0 || h.Limit != 1 {
			return "", bad
		}
		u.RawQuery = url.Values{"$select": {"count(*) as civic_count"}}.Encode()
		return u.String(), nil
	}
	var fields []string
	dir := " asc"
	switch h.Order {
	case "source":
	case "tail":
		if base.Mode != "socrata" || h.Offset != 0 {
			return "", bad
		}
	case "early", "late":
		fields = q.Columns[len(q.Columns)-1:]
		if q.DatasetID == "qg74-87s9" && slices.Equal(q.Columns[len(q.Columns)-2:], []string{"ano", "mes"}) {
			fields = q.Columns[len(q.Columns)-2:]
		}
	case "south", "north":
		if len(q.Columns) < 3 || !strings.HasPrefix(strings.ToLower(q.Columns[0]), "lat") {
			return "", bad
		}
		fields = q.Columns[:1]
	default:
		return "", bad
	}
	if h.Order == "late" || h.Order == "north" {
		dir = " desc"
	}
	var sort []string
	for _, f := range fields {
		sort = append(sort, f+dir)
	}
	switch base.Mode {
	case "socrata":
		params.Set("$limit", limit)
		params.Set("$offset", offset)
		projection := strings.Join(q.Columns, ",")
		if h.PublisherPoint {
			projection += ",geocoded_column"
		}
		params.Set("$select", projection+",:id as civic_row_id")
		params.Set("$order", strings.Join(append(sort, ":id"), ","))
		if h.Order == "tail" {
			params.Set("$order", ":id desc")
		}
		if len(fields) > 0 {
			params.Set("$where", fields[0]+" is not null")
		}
	case "ckan_datastore":
		params.Set("resource_id", q.ResourceID)
		params.Set("limit", limit)
		params.Set("offset", offset)
		params.Set("fields", "_id,"+strings.Join(historyColumns(q), ","))
		params.Set("sort", strings.Join(append(sort, "_id asc"), ","))
	default:
		return "", bad
	}
	u.RawQuery = params.Encode()
	return u.String(), nil
}

func decodeHistory(ctx context.Context, base Result, h HistoryQuery, p payload) (HistoryPage, []map[string]any, error) {
	raw, err := historyURL(base, h)
	if err != nil {
		return HistoryPage{}, nil, err
	}
	if err = ctx.Err(); err != nil {
		return HistoryPage{}, nil, err
	}
	if !validInputPayload(base.Request, raw, p, false) || p.ResolvedURL != "" || len(p.Data) > maxResponse {
		return HistoryPage{}, nil, fail("digest_mismatch", "history receipt differs from the expected page")
	}
	meta := HistoryPage{Query: h, Source: p.Source}
	q := base.Request
	q.Limit, q.Offset = h.Limit, h.Offset
	if h.ResourceID != "" {
		q.ResourceID = h.ResourceID
	}
	bad := fail("schema_changed", "invalid history page")
	if h.Order == "count" {
		var a []struct {
			Count string `json:"civic_count"`
		}
		if !tabular.UniqueJSON(p.Data) || json.Unmarshal(p.Data, &a) != nil || len(a) != 1 {
			return meta, nil, bad
		}
		n, err := strconv.Atoi(a[0].Count)
		if err != nil || n < 0 {
			return meta, nil, bad
		}
		meta.Total = &n
		return meta, nil, nil
	}
	var rows []map[string]any
	if base.Mode == "socrata" {
		dec := json.NewDecoder(bytes.NewReader(p.Data))
		dec.UseNumber()
		if !tabular.UniqueJSON(p.Data) || dec.Decode(&rows) != nil || rows == nil || len(rows) > q.Limit {
			return meta, nil, bad
		}
		for _, row := range rows {
			if row == nil {
				return meta, nil, bad
			}
			if h.PublisherPoint && recoverAirPoint(row) {
				meta.Recovered++
			}
			for k := range row {
				if k != "civic_row_id" && !slices.Contains(q.Columns, k) {
					return meta, nil, bad
				}
			}
			row["_id"] = row["civic_row_id"]
			delete(row, "civic_row_id")
		}
	} else {
		legacy := legacyCleaning(q)
		q.Columns = append(slices.Clone(historyColumns(q)), "_id")
		fetch := func(context.Context, string) ([]byte, error) { return p.Data, nil }
		var page Result
		if base.Mode == "ckan_datastore" {
			page, err = ckanRows(ctx, fetch, "", q)
		} else {
			page, err = dibaCIDO(ctx, q, "", fetch)
		}
		if err != nil {
			return meta, nil, err
		}
		rows, meta.Total = page.Rows, page.Total
		if legacy {
			for _, row := range rows {
				if err := normalizeCleaning(row); err != nil {
					return meta, nil, err
				}
			}
		}
	}
	seen := map[string]bool{}
	for _, row := range rows {
		key, ok := historyRowID(row)
		if !ok || seen[key] {
			return meta, nil, fail("schema_changed", "missing or duplicate native row ID")
		}
		seen[key] = true
	}
	meta.Rows = len(rows)
	return meta, rows, nil
}

func historyRowID(row map[string]any) (string, bool) {
	switch v := row["_id"].(type) {
	case string:
		return v, strings.TrimSpace(v) != "" && len(v) <= 256 && strings.IndexFunc(v, unicode.IsControl) < 0
	case json.Number:
		_, err := v.Int64()
		return string(v), err == nil
	}
	return "", false
}

func historyBytes(root, folder, id string, limit int) ([]byte, error) {
	if !snapshot.DigestPattern.MatchString(id) {
		return nil, fail("invalid_request", "expected history digest")
	}
	dir := filepath.Join(root, folder)
	path := filepath.Join(dir, id+".json")
	missing := fail("history_not_found", "history capture unavailable")
	if s, err := os.Lstat(dir); err != nil || !s.IsDir() {
		return nil, missing
	}
	if s, err := os.Lstat(path); err != nil || !s.Mode().IsRegular() {
		return nil, missing
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, missing
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil || len(b) > limit || snapshot.Hash(b) != id {
		return nil, fail("digest_mismatch", "modified history capture")
	}
	return b, nil
}
func putHistoryBytes(root, folder string, b []byte, limit int) (string, error) {
	if len(b) > limit {
		return "", fail("budget_exceeded", "history input too large")
	}
	id := snapshot.Hash(b)
	dir := filepath.Join(root, folder)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	if s, err := os.Lstat(dir); err != nil || !s.IsDir() {
		return "", fail("store_error", "invalid history directory")
	}
	f, err := os.CreateTemp(dir, ".history-")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	closeErr := f.Close()
	if err != nil || closeErr != nil || os.Chmod(f.Name(), 0400) != nil {
		return "", fmt.Errorf("cannot write history input")
	}
	if err = os.Link(f.Name(), filepath.Join(dir, id+".json")); err != nil && !os.IsExist(err) {
		return "", err
	}
	_, err = historyBytes(root, folder, id, limit)
	return id, err
}

func (e *Engine) CaptureHistory(ctx context.Context, root string, base Result, h HistoryQuery) (HistoryPage, error) {
	raw, err := historyURL(base, h)
	if err != nil {
		return HistoryPage{}, err
	}
	p, err := e.download(ctx, raw)
	if err != nil {
		return HistoryPage{}, err
	}
	page, _, err := decodeHistory(ctx, base, h, p)
	if err != nil {
		return HistoryPage{}, err
	}
	_, err = putHistoryBytes(root, historyBodies, p.Data, maxResponse)
	return page, err
}

// HistoryBase recovers the complete resource list from the same pinned CKAN
// package as the selected prefix. Never accept caller-supplied download URLs.
func HistoryBase(ctx context.Context, root, id string) (Result, error) {
	p, err := ReadSample(ctx, root, id)
	if err != nil || p.Mode != "ckan_datastore" {
		return p, err
	}
	data, err := historyBytes(root, sampleDir, id, maxCapture)
	if err != nil {
		return Result{}, err
	}
	var rec sampleFile
	var meta struct{ Result ckanPackage }
	if json.Unmarshal(data, &rec) != nil || json.Unmarshal(rec.Metadata, &meta) != nil {
		return Result{}, fail("digest_mismatch", "invalid sample metadata")
	}
	d, err := meta.Result.dataset(p.Portal)
	if err != nil || d.ID != p.Request.DatasetID {
		return Result{}, fail("digest_mismatch", "wrong history dataset")
	}
	p.Datasets[0].Resources = d.Resources
	return p, nil
}
