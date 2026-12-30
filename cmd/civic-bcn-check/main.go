// Command civic-bcn-check checks a fixed Barcelona catalogue against an earlier replay.
package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/publichttp"
	"github.com/xyzzylabs/civic-data-mcp/internal/fileprobe"
)

const base = "https://opendata-ajuntament.barcelona.cat/data"

var uuid = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

type resource struct {
	ID, Name, Format, URL, State string
	Package                      string `json:"package_id"`
	Active                       bool   `json:"datastore_active"`
	Token                        string `json:"token_required"`
	Size                         json.RawMessage
}
type dataset struct {
	ID, Name  string
	Resources []resource
}
type catalog struct {
	Success bool
	Result  struct {
		Count   int
		Results []dataset
	}
}
type previous struct {
	ID       string `json:"dataset_id"`
	Resource string `json:"resource_id"`
	Status   string
}
type replay struct {
	Version string
	Rows    []previous
}

func public(r resource) bool { return r.State == "active" && (r.Token == "" || r.Token == "No") }
func dataURL(id string) string {
	return base + "/api/3/action/datastore_search?fields=_id&limit=2&offset=0&resource_id=" + id + "&sort=_id+asc"
}
func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

type attempt struct {
	keyIDs   []int
	keyTotal int
	Service  *serviceInfo `json:"service,omitempty"`
	ID       string       `json:"resource_id"`
	Format   string       `json:"format"`
	Via      string       `json:"via"`
	Level    string       `json:"level"`
	Reason   string       `json:"reason"`
	Observed int          `json:"observed"`
	Receipts []receipt    `json:"requests"`
}
type observation struct {
	ID         string    `json:"dataset_id"`
	Slug       string    `json:"slug"`
	Prior      string    `json:"previous_status"`
	Original   string    `json:"previous_resource_id,omitempty"`
	Restricted int       `json:"restricted_resources,omitempty"`
	Level      string    `json:"level"`
	Selected   string    `json:"selected_resource_id,omitempty"`
	Attempts   []attempt `json:"attempts"`
}
type report struct {
	Large       bool           `json:"large_gpkg,omitempty"`
	Services    bool           `json:"services,omitempty"`
	SmallFiles  bool           `json:"small_files"`
	Cartography bool           `json:"cartobcn"`
	Schema      string         `json:"schema"`
	Catalog     string         `json:"catalog_sha256"`
	Replay      string         `json:"replay_sha256"`
	Counts      map[string]int `json:"counts"`
	Missing     map[string]int `json:"previously_unsampled"`
	Rows        []observation  `json:"rows"`
}

func dataStore(b []byte, id string, complete bool) (string, int, string) {
	var v struct {
		Success bool
		Result  struct {
			ID                   string `json:"resource_id"`
			Limit, Offset, Total *int
			Fields               []struct{ ID string }
			Records              []map[string]int
		}
	}
	x := &v.Result
	if !complete || !jsoncheck.UniqueJSON(b) || json.Unmarshal(b, &v) != nil || !v.Success || x.ID != id || x.Limit == nil || *x.Limit != 2 || x.Offset == nil || *x.Offset != 0 || x.Total == nil || *x.Total < 0 || len(x.Fields) != 1 || x.Fields[0].ID != "_id" || x.Records == nil || len(x.Records) != min(2, *x.Total) {
		return "review", 0, "invalid_datastore_page"
	}
	prev := 0
	for _, row := range x.Records {
		if len(row) != 1 || row["_id"] <= prev {
			return "review", 0, "invalid_row_key"
		}
		prev = row["_id"]
	}
	if len(x.Records) == 0 {
		return "empty", 0, "empty_datastore"
	}
	return "row_keys", len(x.Records), "technical_ids_only"
}

func classify(b []byte, kind string, complete bool) (string, int, string) {
	switch kind {
	case "gpkg":
		return fileprobe.GeoPackage(b)
	case "zip", "kmz", "gtfs", "shp", "7z", "application/x-7z-compressed":
		if !complete {
			b = b[:min(prefix, len(b))]
		}
		return fileprobe.Archive(b, kind, complete)
	default:
		return fileprobe.Records(b, kind, complete)
	}
}

func (s *session) probe(r resource, via string) (attempt, error) {
	kind := strings.ToLower(r.Format)
	a := attempt{ID: r.ID, Format: kind, Via: via, Level: "review"}
	key, addr, limit, first := "file-"+r.ID, r.URL, prefix, r
	if via == "datastore" {
		key, addr, limit, first = "datastore-"+r.ID, dataURL(r.ID), 32<<10, resource{}
	} else if kind == "gpkg" || kind == "zip" {
		limit = 512 << 10
	}
	if s.carto && kind == "shp" && via == "file" {
		key = "carto-" + r.ID
		limit = 512 << 10
	}
	rec, b, err := s.get(key, addr, limit, first)
	if err != nil {
		return a, err
	}
	a.Receipts = append(a.Receipts, rec)
	if rec.Alias != "" {
		rec, b, err = s.get(key+"-static", rec.Alias, limit, resource{})
		if err != nil {
			return a, err
		}
		a.Receipts = append(a.Receipts, rec)
	}
	switch {
	case rec.Problem != "":
		a.Reason = rec.Problem
	case via == "datastore":
		a.Level, a.Observed, a.Reason = dataStore(b, r.ID, rec.Complete)
		if a.Level == "row_keys" {
			a.keyIDs, a.keyTotal = fieldKeyIDs(b)
		}
	default:
		a.Level, a.Observed, a.Reason = classify(b, kind, rec.Complete)
	}
	if s.extended && a.Level == "structure" && !rec.Complete && size(r) <= extendedLimit && (kind == "gpkg" || kind == "application/x-7z-compressed") {
		if e := s.checkSmall(&a, r, rec, b); e != nil {
			return a, e
		}
	}
	return a, nil
}

// Preserve the earlier route when possible. A different file is evidence
// for its own resource only. Prefer a small public file within each format.
var preference = []string{"geojson", "csv", "json", "gpkg", "gtfs", "ics", "txt", "xml", "zip", "shp", "kmz", "application/x-7z-compressed", "wms", "wmts"}

func size(r resource) int64 {
	n, e := strconv.ParseInt(strings.Trim(string(r.Size), "\""), 10, 64)
	if e != nil || n <= 0 {
		return 1 << 62
	}
	return n
}
func choices(d dataset, old previous) ([]resource, int) {
	var list []resource
	restricted := 0
	for _, r := range d.Resources {
		if !public(r) {
			restricted++
			continue
		}
		if r.Active || slices.Contains(preference, strings.ToLower(r.Format)) {
			list = append(list, r)
		}
	}
	rank := func(r resource) int {
		if old.Resource == r.ID {
			return -2
		}
		if r.Active {
			return -1
		}
		return slices.Index(preference, strings.ToLower(r.Format))
	}
	slices.SortFunc(list, func(a, b resource) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(size(a), size(b)), cmp.Compare(a.ID, b.ID))
	})
	return list, restricted
}
func (s *session) check(d dataset, old previous) (observation, error) {
	opts, restricted := choices(d, old)
	row := observation{ID: old.ID, Slug: d.Name, Prior: old.Status, Original: old.Resource, Restricted: restricted, Level: "unsupported", Attempts: []attempt{}}
	if d.ID == "" {
		row.Level = "not_listed"
	} else if restricted == len(d.Resources) && restricted > 0 {
		row.Level = "restricted"
	}
	scores := map[string]int{"review": 1, "empty": 2, "structure": 3, "rows": 4, "row_keys": 4}
	for i, r := range opts {
		// Historical ZIP aliases sometimes moved together. If the smallest
		// was blocked, try the first other eligible publisher-listed ZIP.
		if i == 1 && row.Attempts[0].Reason == "redirect_blocked" && row.Attempts[0].Format == "zip" && strings.EqualFold(r.Format, "zip") {
			for _, candidate := range d.Resources {
				if public(candidate) && !candidate.Active && strings.EqualFold(candidate.Format, "zip") && candidate.ID != opts[0].ID {
					r = candidate
					break
				}
			}
		}
		via := "file"
		if r.Active {
			via = "datastore"
		}
		a, err := s.probe(r, via)
		if err != nil {
			return row, err
		}
		row.Attempts = append(row.Attempts, a)
		if scores[a.Level] > scores[row.Level] {
			row.Level = a.Level
			row.Selected = r.ID
		}
		if a.Observed > 0 || len(row.Attempts) >= 2 || a.Reason == "cooldown" {
			break
		}
	}
	return row, nil
}

func inputs(c catalog, p replay) (map[string]dataset, error) {
	if !c.Success || len(c.Result.Results) != c.Result.Count || c.Result.Count < 1 || c.Result.Count > 1000 || p.Version != "resource-replay/v1" || len(p.Rows) < 1 || len(p.Rows) > 1000 {
		return nil, invalid
	}
	byID := map[string]dataset{}
	ids := map[string]bool{}
	for _, d := range c.Result.Results {
		if !uuid.MatchString(d.ID) || byID[d.ID].ID != "" || d.Name == "" || d.Resources == nil {
			return nil, invalid
		}
		for _, r := range d.Resources {
			if !uuid.MatchString(r.ID) || ids[r.ID] || r.Package != d.ID || r.URL != base+"/dataset/"+d.ID+"/resource/"+r.ID+"/download" {
				return nil, invalid
			}
			ids[r.ID] = true
		}
		byID[d.ID] = d
	}
	seen := map[string]bool{}
	for _, o := range p.Rows {
		if !uuid.MatchString(o.ID) || seen[o.ID] || o.Resource != "" && !uuid.MatchString(o.Resource) || !slices.Contains([]string{"no_capture", "empty_sample", "sample_checked", "not_matched"}, o.Status) {
			return nil, invalid
		}
		seen[o.ID] = true
	}
	return byID, nil
}
func (s *session) run(raw, old []byte) (report, error) {
	var c catalog
	var p replay
	out := report{SmallFiles: s.extended, Cartography: s.carto, Schema: "bcn-availability/v1", Catalog: digest(raw), Replay: digest(old), Counts: map[string]int{}, Missing: map[string]int{}}
	if !jsoncheck.UniqueJSON(raw) || !jsoncheck.UniqueJSON(old) || json.Unmarshal(raw, &c) != nil || json.Unmarshal(old, &p) != nil {
		return out, invalid
	}
	if s.large || s.services {
		out.Schema = "bcn-availability/v2"
		out.Large = s.large
		out.Services = s.services
	}
	byID, err := inputs(c, p)
	if err != nil {
		return out, err
	}
	for _, o := range p.Rows {
		row, err := s.check(byID[o.ID], o)
		if err != nil {
			return out, err
		}
		if s.large && row.Level == "structure" {
			if err = s.checkPackage(&row, byID[o.ID]); err != nil {
				return out, err
			}
		}
		if s.services && row.Level == "review" {
			if err = s.checkService(&row, byID[o.ID]); err != nil {
				return out, err
			}
		}
		out.Rows = append(out.Rows, row)
		out.Counts[row.Level]++
		if o.Status == "no_capture" {
			out.Missing[row.Level]++
		}
		if s.client != nil && len(out.Rows)%25 == 0 {
			fmt.Fprintf(os.Stderr, "%d datasets checked, %d new requests\n", len(out.Rows), s.calls)
		}
	}
	return out, nil
}
func run() error {
	cat := flag.String("catalog", "", "publisher package_search JSON")
	prev := flag.String("replay", "", "resource-replay/v1 JSON")
	out := flag.String("out", "", "private receipt directory")
	online := flag.Bool("online", false, "allow bounded checks of uncached public resources")
	carto := flag.Bool("cartobcn", false, "allow one verified public CartoBCN product redirect for a city SHP")
	extended := flag.Bool("small-files", false, "verify small GeoPackages and 7z CSVs up to 2 MiB (requires bsdtar for 7z)")
	large := flag.Bool("large-gpkg", false, "read deeper into public GeoPackages up to 192 MiB, 320 MiB total")
	local := flag.String("gpkg", "", "check one local GeoPackage offline, without any other flags")
	services := flag.Bool("services", false, "check reviewed municipal WMS, WMTS and CSW routes for unresolved datasets")
	samples := flag.String("sample-dir", "", "offline only, export verified spatial samples to a new directory for civic-index")
	fields := flag.String("field-store", "", "offline only, profile stored portal samples matching the DataStore receipts")
	layerDir := flag.String("layer-dir", "", "offline only, export readable GeoPackage layers into a new private directory")
	layerLimit := flag.Int("layer-limit", 128, "maximum rows per layer, 1 to 256")
	refresh := flag.String("refresh-dir", "", "separate directory for five-row DataStore samples, use -online for initial capture")
	day := flag.String("catalog-date", "", "UTC access date of the saved catalogue (YYYY-MM-DD) for -refresh-dir")
	flag.Parse()
	if (*refresh == "") != (*day == "") || *refresh != "" && (*fields != "" || *samples != "" || *layerDir != "" || *refresh == *out) {
		return invalid
	}
	if *layerLimit < 1 || *layerLimit > 256 || *layerDir != "" && (*online || *samples != "" || *fields != "") {
		return invalid
	}
	if *fields != "" && (*online || *samples != "") {
		return invalid
	}
	if *samples != "" && (*online || !(*services || *large)) {
		return invalid
	}
	if *local != "" {
		if flag.NArg() != 0 || flag.NFlag() != 1 {
			return invalid
		}
		return localPackage(*local)
	}
	if *out == "" || *cat == "" || *prev == "" || flag.NArg() != 0 {
		return fmt.Errorf("expected -catalog, -replay and -out")
	}
	raw, err := bounded(*cat, 32<<20)
	if err != nil {
		return err
	}
	old, err := bounded(*prev, 4<<20)
	if err != nil {
		return err
	}
	s := session{dir: *out, services: *services, large: *large, extended: *extended, carto: *carto}
	if *online && *refresh == "" {
		if err := os.MkdirAll(*out, 0700); err != nil {
			return err
		}
		s.client = publichttp.NewClient()
	}
	if err := s.pin(raw, old); err != nil {
		return err
	}
	result, err := s.run(raw, old)
	if err != nil {
		return err
	}
	if *refresh != "" {
		fresh := session{dir: *refresh}
		if prior, e := os.Stat(*out); e == nil {
			if target, e := os.Stat(*refresh); e == nil && os.SameFile(prior, target) {
				return invalid
			}
		}
		if *online {
			if err = os.MkdirAll(*refresh, 0700); err != nil {
				return err
			}
			fresh.client = publichttp.NewClient()
		}
		if err = fresh.pin(raw, old); err != nil {
			return err
		}
		rep, e := fresh.refreshFields(raw, result, *refresh, *day)
		if e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(rep)
	}
	if *layerDir != "" {
		if err = s.exportLayers(result, raw, *layerDir, *layerLimit); err != nil {
			return err
		}
	}
	if *fields != "" {
		audit, e := fieldAudit(*fields, result, old)
		if e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(audit)
	}
	if *samples != "" {
		if err = s.exportSamples(result, raw, *samples); err != nil {
			return err
		}
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
