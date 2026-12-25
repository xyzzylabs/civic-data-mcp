// Package traffic replays current Barcelona road observations and keeps
// itinerary diagnostics independent of the street section reference.
package traffic

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

const (
	clock        = "Europe/Madrid"
	mapFile      = "transit_relacio_trams.csv"
	stateFields  = "traffic554.json"
	travelFields = "traffic553.json"
)

func fail(code, message string) error { return &snapshot.Error{Code: code, Message: message} }

// Import uses the registered native adapters. Only reviewed monthly CSV
// editions and the corresponding published field definitions are allowed.
// A repeated import verifies and reuses the same immutable snapshots.
func Import(ctx context.Context, root, pins, dir, file string) (Request, error) {
	var q Request
	var defs string
	switch {
	case strings.HasSuffix(file, "_TRAMS_TRAMS.csv"):
		defs = stateFields
	case strings.HasSuffix(file, "_ITINERARIS_ITINERARIS.csv"):
		defs = travelFields
	default:
		return q, fail("unsupported_edition", "expected a registered TRAMS or ITINERARIS filename")
	}
	load := func(name, month string) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		adapter, ok := tabular.Adapter(name)
		if !ok {
			return "", fail("unsupported_edition", "unregistered Barcelona traffic edition")
		}
		s, err := snapshot.Import(filepath.Join(root, "traffic"), pins, filepath.Join(dir, name), month, adapter)
		return s.ID, err
	}
	var err error
	q.SnapshotID, err = load(file, strings.Replace(file[:7], "_", "-", 1))
	if err != nil {
		return Request{}, err
	}
	q.MetadataID, err = load(defs, "")
	if err != nil {
		return Request{}, err
	}
	if defs == stateFields {
		q.GeometryID, err = load(mapFile, "")
		if err != nil {
			return Request{}, err
		}
	}
	q.RoadClock = clock
	q.Limit = 3
	if _, err = Read(ctx, root, q); err != nil {
		return Request{}, err
	}
	return q, nil
}

type Source struct {
	SnapshotID string `json:"snapshot_id"`
	Publisher  string `json:"publisher"`
	File       string `json:"file"`
	URL        string `json:"url"`
	AccessDate string `json:"access_date"`
	SHA256     string `json:"sha256"`
	Bytes      int64  `json:"bytes"`
	Rows       int    `json:"rows"`
}

type source struct {
	m          snapshot.Manifest
	kind       string
	index, raw []byte
}

func open(root, id string, e *Evidence, indexed bool) (source, error) {
	var m snapshot.Manifest
	var b, raw []byte
	var err error
	store := filepath.Join(root, "traffic")
	if indexed {
		// Still hash every source byte and verify the snapshot manifest
		// and index. No raw CSV buffer is needed on a cache hit.
		m, b, err = snapshot.LoadIndex(store, id)
	} else {
		m, b, raw, err = snapshot.LoadSource(store, id)
	}
	if err != nil {
		return source{}, err
	}
	idx, err := tabular.Decode(m, b)
	if err != nil {
		return source{}, err
	}
	if (!indexed && int64(len(raw)) != m.Bytes) || m.Profile != nil {
		return source{}, fail("schema_changed", "invalid traffic snapshot")
	}
	if len(e.Inputs) > 0 && e.Synthetic != m.Input.Synthetic {
		return source{}, fail("invalid_request", "cannot mix synthetic and public inputs")
	}
	e.Synthetic = m.Input.Synthetic
	e.Inputs = append(e.Inputs, Source{id, m.Publisher, m.Input.File, m.Input.URL, m.AccessDate, m.Input.SHA256, m.Bytes, idx.Rows})
	return source{m, idx.Kind, b, raw}, nil
}

// Refuse stale dictionary links, changed units and incompatible legends.
// TRAMS supplies its code legend in the real-time section only.
func (s source) dictionary(data source) error {
	if s.kind != "ckan" || s.m.DatasetID != data.m.DatasetID {
		return fail("invalid_request", "traffic dictionary must describe the same data set")
	}
	match := 0
	_, err := tabular.Visit(s.m, s.index, s.raw, func(row []string) error {
		if row[0] == data.m.DistributionID && row[1] == data.m.Input.File && strings.EqualFold(row[2], "csv") {
			match++
		}
		return nil
	})
	if err != nil {
		return err
	}
	bad := fail("schema_changed", "expected the reviewed traffic field definitions and matching monthly resource")
	var doc struct {
		Result struct{ Extras []struct{ Key, Value string } }
	}
	if match != 1 || json.Unmarshal(s.raw, &doc) != nil {
		return bad
	}
	fields := map[string]string{}
	for _, f := range doc.Result.Extras {
		if _, ok := fields[f.Key]; ok {
			return bad
		}
		fields[f.Key] = f.Value
	}
	if data.kind == "traffic" {
		if fields["03.estatActual"] != "Estat actual del tram" ||
			!strings.Contains(fields["*03.Tercer valor"], "0 = sense dades (sensor no està funcionant) / 1 = molt fluid / 2 = fluid / 3 = dens / 4 = molt dens / 5 = congestió / 6 = tallat") {
			return bad
		}
	} else if fields["04.tempsActual"] != "Temps actual en segons" ||
		!strings.Contains(fields["02.infoDisponible"], "0 = no disponible / 1 = disponible") {
		return bad
	}
	return nil
}

func (s source) month() (time.Time, time.Time, error) {
	if s.kind != "traffic" && s.kind != "travel" {
		return time.Time{}, time.Time{}, fail("invalid_request", "expected TRAMS or ITINERARIS")
	}
	return snapshot.Month(s.m.DeclaredMonth, clock)
}
