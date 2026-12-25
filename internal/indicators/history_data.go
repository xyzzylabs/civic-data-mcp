package indicators

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"maps"
	"path/filepath"
	"slices"
)

type observationData struct {
	Observation
	dataset, portal, resource, mode, tableURL string
	filters                                   map[string]string
	values                                    *valueIndex
}

func (v observationData) sameSource(w observationData) bool {
	return v.dataset == w.dataset && v.portal == w.portal && v.resource == w.resource && v.mode == w.mode && v.tableURL == w.tableURL && maps.Equal(v.filters, w.filters)
}

type seriesReader struct {
	budget    int64
	remaining int
	fields    []string
	keys      []ValueKey
	side      ValueSide
	seen      map[string]bool
}

func (r *seriesReader) init(fields *SeriesFields) error {
	r.budget = 128 << 20
	r.remaining = 200000
	r.seen = map[string]bool{}
	if fields == nil {
		return nil
	}
	if fields.Details < 0 || fields.Details > 100 {
		return invalid("detail_limit must be between 0 and 100")
	}
	r.side = ValueSide{Field: fields.Field, Decimal: fields.Decimal, Flags: fields.Flags}
	for _, k := range fields.Keys {
		r.keys = append(r.keys, ValueKey{Left: k})
	}
	var err error
	r.fields, err = seriesColumns(Measure{Field: r.side.Field}, r.side, r.keys, true, nil)
	return err
}
func (r *seriesReader) add(v *observationData, row map[string]any) error {
	if v.values == nil {
		return nil
	}
	if r.remaining <= 0 {
		return fail("budget_exceeded", "at most 200000 keyed rows per history request")
	}
	r.remaining--
	return v.values.add(row, Measure{Field: r.side.Field}, r.side, r.keys, true, nil)
}

func (r *seriesReader) pin(root, folder, id string) error {
	if !snapshot.DigestPattern.MatchString(id) || r.seen[id] {
		return invalid("expected distinct version and page IDs")
	}
	r.seen[id] = true
	path := filepath.Join(root, folder, id+".json")
	if folder == tables.TableDir {
		path = filepath.Join(root, folder, id, "source")
	}
	return charge(path, &r.budget)
}
func receipt(s portals.Source) DataReceipt {
	return DataReceipt{s.URL, s.AccessDate, s.SHA256, s.Bytes}
}
func (r *seriesReader) portal(ctx context.Context, root string, q DataVersion, v *observationData) error {
	ids, folder := q.Samples, "portal-samples"
	if q.Capture != "" {
		ids, folder = []string{q.Capture}, "portal-pages"
	}
	if len(ids) < 1 || len(ids) > 8 {
		return invalid("expected one capture or one to eight sample IDs")
	}
	var first, prev portals.Result
	rows := sha256.New()
	encode := json.NewEncoder(rows)
	var queries []portals.Request
	for i, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := r.pin(root, folder, id); err != nil {
			return err
		}
		var p portals.Result
		var err error
		if q.Capture != "" {
			p, err = portals.Replay(ctx, root, portals.Lookup{ID: id})
		} else {
			p, err = portals.ReadSample(ctx, root, id)
		}
		if err != nil {
			return err
		}
		if len(p.Sources) != 2 || len(p.Datasets) != 1 || p.Request.DatasetID == "" || p.Datasets[0].ID != p.Request.DatasetID || p.Request.GroupBy != "" || p.Request.Query != "" || p.Request.PreferredMunicipality != "" || p.Realtime != nil || p.IdescatSelection != nil {
			return invalid("expected one tabular portal query with metadata and one page receipt")
		}
		switch p.Mode {
		case "ckan_datastore", "socrata", "ods_records", "diba_cido":
		default:
			return invalid("unsupported source history route")
		}
		if i == 0 {
			first = p
			v.portal, v.dataset, v.resource, v.mode, v.filters = p.Portal, p.Request.DatasetID, p.Request.ResourceID, p.Mode, p.Request.Filters
			v.Date = p.Sources[1].AccessDate
			meta := receipt(p.Sources[0])
			v.Metadata = &meta
			v.Window.Offset = p.Request.Offset
		} else if err := validateValuePage(first, p, r.fields, &prev); err != nil {
			return err
		}
		for _, field := range r.fields {
			if len(p.Request.Columns) > 0 && !slices.Contains(p.Request.Columns, field) ||
				!slices.ContainsFunc(p.Datasets[0].Fields, func(f portals.Field) bool { return f.Name == field }) {
				return invalid("history field missing from portal schema or projection")
			}
		}
		v.Sources = append(v.Sources, receipt(p.Sources[1]))
		v.Window.More = p.More
		v.Window.Rows += len(p.Rows)
		for _, row := range p.Rows {
			if err := encode.Encode(row); err != nil {
				return err
			}
			if err := r.add(v, row); err != nil {
				return err
			}
		}
		queries = append(queries, p.Request)
		prev = p
	}
	raw, _ := json.Marshal(queries)
	v.Window.QuerySHA = snapshot.Hash(raw)
	v.Window.RowsSHA = hex.EncodeToString(rows.Sum(nil))
	return nil
}

func (r *seriesReader) table(ctx context.Context, root, id string, v *observationData) error {
	if err := r.pin(root, tables.TableDir, id); err != nil {
		return err
	}
	var positions []int
	digest := sha256.New()
	encode := json.NewEncoder(digest)
	row := make(map[string]any, len(r.fields))
	result, err := tables.Scan(ctx, root, id, nil, func(columns, values []string) error {
		if v.Window.Rows == 0 {
			if err := encode.Encode(columns); err != nil {
				return err
			}
			if len(r.fields) > 0 {
				var err error
				positions, err = tables.Positions(columns, r.fields)
				if err != nil {
					return err
				}
			}
		}
		v.Window.Rows++
		if err := encode.Encode(values); err != nil {
			return err
		}
		for i, k := range positions {
			if values[k] == tables.Null {
				row[r.fields[i]] = nil
			} else {
				row[r.fields[i]] = values[k]
			}
		}
		return r.add(v, row)
	})
	if err != nil {
		return err
	}
	pin := result.Table.Pin
	v.Date = pin.AccessDate
	v.tableURL, v.dataset, v.mode, v.portal = pin.URL, pin.DatasetID, "table", "file"
	v.Sources = []DataReceipt{{pin.URL, pin.AccessDate, pin.SHA256, result.Table.Bytes}}
	raw, _ := json.Marshal(result.Query)
	v.Window.QuerySHA = snapshot.Hash(raw)
	v.Window.RowsSHA = hex.EncodeToString(digest.Sum(nil))
	return nil
}

func (r *seriesReader) read(ctx context.Context, root string, q DataVersion) (observationData, error) {
	var v observationData
	if q.Capture != "" && len(q.Samples) > 0 || q.Table != "" && (q.Capture != "" || len(q.Samples) > 0) {
		return v, invalid("supply exactly one version type")
	}
	v.Window = &Window{}
	if len(r.fields) > 0 {
		v.values = newValueIndex(r.side.Field)
	}
	var err error
	if q.Table != "" {
		err = r.table(ctx, root, q.Table, &v)
	} else {
		err = r.portal(ctx, root, q, &v)
	}
	if err != nil {
		return observationData{}, err
	}
	if x := v.values; x != nil {
		x.Offset, x.More = v.Window.Offset, v.Window.More
		v.Coverage = &SeriesCoverage{x.Keys, x.Duplicates, x.NoKey, x.Flagged, x.Missing, x.Invalid}
	}
	return v, nil
}

func (h *HistoryReport) data(ctx context.Context, root string) error {
	var reader seriesReader
	if err := reader.init(h.Request.Values); err != nil {
		return err
	}
	details := 0
	if h.Request.Values != nil {
		details = h.Request.Values.Details
	}
	var series SourceSeries
	var prev observationData
	h.Mode = "observations"
	h.Note = "Versions follow the supplied order within an access day. Rows hashes include order and projection. Numeric changes use exact published numbers on the selected keys and assume stable units. Added and removed refer only to these windows. A changing live reading is not evidence of a historical correction."
	for i, selection := range h.Request.Versions {
		if err := ctx.Err(); err != nil {
			return err
		}
		v, err := reader.read(ctx, root, selection)
		if err != nil {
			return err
		}
		v.Order, err = orderBasis(prev.Date, v.Date)
		if err != nil {
			return err
		}
		if i == 0 {
			series.Portal, series.Dataset, series.Resource = v.portal, v.dataset, v.resource
			v.Status = "baseline"
		} else {
			if !v.sameSource(prev) {
				return invalid("dataset, portal, resource, route, table URL or filters changed across versions")
			}
			same := v.Window.QuerySHA == prev.Window.QuerySHA
			v.Window.SameQuery = &same
			switch {
			case !same:
				v.Status = "different_windows"
			case prev.Window.RowsSHA == v.Window.RowsSHA:
				v.Status = "same_rows"
			default:
				v.Status = "rows_changed"
			}
			if v.values != nil {
				delta := valueDelta(prev.values, v.values, details)
				details -= len(delta.Changes)
				delta.Partial = delta.Partial || !same
				v.Delta = &delta
				h.Summary["compared_values"] += delta.Compared
				h.Summary["changed_values"] += delta.Changed
				if delta.Partial {
					h.Summary["partial_comparisons"]++
				}
			}
		}
		h.Summary[v.Status]++
		series.Versions = append(series.Versions, v.Observation)
		prev = v
	}
	h.Rows = append(h.Rows, series)
	h.Total = 1
	return nil
}
