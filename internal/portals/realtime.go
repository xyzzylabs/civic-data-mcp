package portals

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

// Source IDs, links and resource formats were verified against the publisher
// catalogues on 2026-12-23. See docs/gtfs-rt.md for receipts and limitations.
const renfeRTBase = "https://gtfsrt.renfe.com/"
const fgcRTBase = "https://dadesobertes.fgc.cat" + odsPath + "/"
const fgcRTResource = "gtfs-rt"

type RTFeed struct {
	Portal         string `json:"portal"`
	DatasetID      string `json:"dataset_id"`
	Kind           string `json:"kind"`
	Service        string `json:"service"`
	Alias          string `json:"alias"`
	ResourceID     string `json:"resource_id"`
	JSONResourceID string `json:"json_resource_id,omitempty"`
}

var rtFeeds = []RTFeed{
	{"fgc", "vehicle-positions-gtfs_realtime", "vehicle_positions", "FGC", "vehicle_positions", fgcRTResource, ""},
	{"fgc", "trip-updates-gtfs_realtime", "trip_updates", "FGC", "trip_updates", fgcRTResource, ""},
	{"fgc", "alerts-gtfs_realtime", "alerts", "FGC", "alerts", fgcRTResource, ""},
	{"renfe", "ebed52c6-7c31-459d-8bc1-299c54bb9dca", "vehicle_positions", "Cercanías", "vehicle_positions", "e810ab4f-767a-413b-9f44-519cb1f647d5", "f0926098-e517-41ff-a23f-71f8a9ba5498"},
	{"renfe", "647fff62-b0a3-487c-a296-23508f79aa5b", "trip_updates", "Cercanías", "trip_updates", "f48d8424-e732-4ed7-99bf-cacf67372f24", "6e33c62e-0d84-420c-9ab1-54940c0f8aae"},
	{"renfe", "f28e345f-e9a3-4d08-ab56-15c9418c2737", "alerts", "Renfe", "alerts", "839f1841-1e24-4e47-a7ce-a5d8e62d8a16", "3634402c-4972-4007-8bf0-42d33aeb1b68"},
	{"renfe", "33295692-0761-4b56-abfe-2644a08ebb88", "vehicle_positions", "AV/LD/MD", "vehicle_positions_LD", "339a6a17-f73b-4385-a984-20568081f241", "dec31ddc-dcd4-4834-9907-70824c87e1bf"},
	{"renfe", "ee1b1641-8f3a-4ee9-bde0-86d9a815fda2", "trip_updates", "AV/LD/MD", "trip_updates_LD", "4c4624c8-c5af-4728-941a-2460f2d45831", "d772c2a8-26e8-4419-b25a-5967fe279c8f"},
}

type RTDirectory struct {
	Feeds []RTFeed `json:"feeds"`
	Note  string   `json:"note"`
}

func ListRT(_ string, _ struct{}) (RTDirectory, error) {
	return RTDirectory{rtFeeds, "Use portal and dataset_id or alias with describe_portal_dataset, query_portal or capture_portal. Default Protobuf. Renfe also accepts the JSON resource ID. Use read_gtfs_rt to page through one saved feed without mixing timestamps."}, nil
}

func rtSpec(portal, id string) (RTFeed, bool) {
	for _, s := range rtFeeds {
		if s.Portal == portal && (s.DatasetID == id || s.Alias == id) {
			return s, true
		}
	}
	return RTFeed{}, false
}

// Only the registered publisher + package + resource + exact HTTPS endpoint
// tuple can enable a cross-host CKAN download.
func renfeRTMode(id string, r ckanResource) string {
	spec, ok := rtSpec("renfe", id)
	if !ok || spec.DatasetID != id {
		return ""
	}
	base := renfeRTBase + spec.Alias
	switch {
	case r.ID == spec.ResourceID && r.URL == base+".pb" && (r.Format == "GTFS-RT" || r.Format == "PB"):
		return "gtfs_rt_pb"
	case r.ID == spec.JSONResourceID && r.URL == base+".json" && r.Format == "JSON":
		return "gtfs_rt_json"
	}
	return ""
}

func renfeEndpoint(raw string) bool {
	for _, s := range rtFeeds {
		if s.Portal == "renfe" && (raw == renfeRTBase+s.Alias+".pb" || raw == renfeRTBase+s.Alias+".json") {
			return true
		}
	}
	return false
}

func realTimeURL(raw string) bool {
	if strings.HasPrefix(raw, renfeRTBase) {
		return true
	}
	for _, s := range rtFeeds {
		if s.Portal == "fgc" && strings.HasPrefix(raw, fgcRTBase+s.DatasetID+"/") {
			return true
		}
	}
	return false
}

var fgcFileID = regexp.MustCompile("^[0-9a-f]{32}$")
var fgcNames = map[string]string{"vehicle_positions": "vehicleposition.pb", "trip_updates": "tripupdates.pb", "alerts": "alerts.pb"}

func fgcResource(spec RTFeed) Resource {
	return Resource{ID: fgcRTResource, Name: fgcNames[spec.Kind], Format: "GTFS-RT", Mode: "gtfs_rt_pb"}
}
func fgcRecordURL(spec RTFeed) string {
	return fgcRTBase + spec.DatasetID + "/records?limit=5&offset=0"
}
func fgcFileURL(spec RTFeed, raw []byte) (string, error) {
	var page struct {
		Total   *int `json:"total_count"`
		Results []struct {
			File struct{ Filename, Format, ID, URL string }
		}
	}
	bad := fail("schema_changed", "expected a single official FGC GTFS-RT file")
	if len(raw) > 32<<10 || !tabular.UniqueJSON(raw) || json.Unmarshal(raw, &page) != nil || page.Total == nil || *page.Total != 1 || len(page.Results) != 1 {
		return "", bad
	}
	f := page.Results[0].File
	target := fgcRTBase + spec.DatasetID + "/files/" + f.ID
	if f.Filename != fgcNames[spec.Kind] || f.Format != "pb" || !fgcFileID.MatchString(f.ID) || f.URL != target {
		return "", bad
	}
	return target, nil
}

// Pre-0.20 captures have only the catalogue and its file pointer. Recreate
// those results exactly without opening or projecting an absent binary.
type legacyFGCPointer struct{}

func fgcRealtime(ctx context.Context, op string, q Request, d Dataset, spec RTFeed, fetch Fetch) (Result, error) {
	if q.ResourceID != "" && q.ResourceID != fgcRTResource {
		return Result{}, fail("invalid_request", "unexpected FGC feed resource")
	}
	d.Resources = append([]Resource{fgcResource(spec)}, d.Resources...)
	d.Fields = rtFields(spec.Kind)
	if op == "describe" {
		out := Result{Mode: "gtfs_rt_pb", Total: count(len(d.Fields)), Note: "Decoded GTFS Realtime. Select the original dataset ID as resource_id to read the file record only."}
		d.Fields, out.More = slicePage(d.Fields, q)
		out.Datasets = []Dataset{d}
		return out, nil
	}
	if err := checkRTFields(d.Fields, q); err != nil {
		return Result{}, err
	}
	b, err := fetch(ctx, fgcRecordURL(spec))
	if err != nil {
		return Result{}, err
	}
	url, err := fgcFileURL(spec, b)
	if err != nil {
		return Result{}, err
	}
	out, err := rtFetch(ctx, fetch, url, "protobuf", spec, q)
	if err != nil {
		return Result{}, err
	}
	d.Resources = d.Resources[:1]
	out.Datasets = []Dataset{d}
	return out, nil
}

func checkRTFields(fields []Field, q Request) error {
	// Validate against the schema even if the feed is empty or a different
	// filter excludes every row before an array-valued field is inspected.
	for _, field := range fields {
		if _, selected := q.Filters[field.Name]; selected && field.Type == "array" {
			return fail("invalid_request", "use scalar filter columns")
		}
	}
	return checkFields(fields, q)
}

func rtFetch(ctx context.Context, fetch Fetch, url, encoding string, spec RTFeed, q Request) (Result, error) {
	fields := rtFields(spec.Kind)
	if err := checkRTFields(fields, q); err != nil {
		return Result{}, err
	}
	b, err := fetch(ctx, url)
	if err != nil {
		return Result{}, err
	}
	rows, info, err := decodeRT(b, encoding, spec)
	if err != nil {
		return Result{}, err
	}
	out, err := pageRows(rows, fields, q)
	if err != nil {
		return Result{}, err
	}
	out.Datasets = []Dataset{{Fields: fields}}
	out.Mode = "gtfs_rt_" + map[string]string{"protobuf": "pb", "json": "json"}[encoding]
	out.Realtime = info
	out.Note = "One snapshot. Repeated IDs are retained. The feed timestamp is not an individual vehicle observation. Missing delay does not mean on time. Use read_gtfs_rt on one capture for stable pagination."
	return out, nil
}

// RTRequest is an independent page over the full original snapshot, even
// when the capture was filtered. No network operation is available here.
type RTRequest struct {
	ID      string            `json:"capture_id"`
	Filters map[string]string `json:"filters,omitempty"`
	Columns []string          `json:"columns,omitempty"`
	Limit   int               `json:"limit,omitempty"`
	Offset  int               `json:"offset,omitempty"`
}

func ReadRT(ctx context.Context, store string, q RTRequest) (Result, error) {
	return replayWith(ctx, store, Lookup{ID: q.ID}, false, &q)
}
