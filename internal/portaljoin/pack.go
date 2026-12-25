package portaljoin

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

// PackSource identifies the verified bytes and the operator mapping used by
// this join. A full input file does not establish full publisher coverage.
type PackSource struct {
	SnapshotID string `json:"snapshot_id"`
	City       string `json:"city"`
	Publisher  string `json:"publisher"`
	URL        string `json:"url"`
	AccessDate string `json:"access_date"`
	SHA256     string `json:"sha256"`
	Bytes      int64  `json:"bytes"`
	Latitude   string `json:"latitude,omitempty"`
	Longitude  string `json:"longitude,omitempty"`
	Date       string `json:"date_column,omitempty"`
}

func readPack(ctx context.Context, root, id string, budget *int) (table, error) {
	if err := ctx.Err(); err != nil {
		return table{}, err
	}
	m, index, raw, err := snapshot.LoadSource(root, id)
	if err != nil {
		return table{}, err
	}
	if m.Profile == nil || m.Transform != tabular.Version {
		return table{}, invalid("expected an installed CSV, flat JSON or GeoJSON table pack snapshot")
	}
	*budget -= len(raw)
	if *budget < 0 || !tabular.PackJoinable(m) {
		return table{}, fail("budget_exceeded", "pack joins allow 500000 rows and 4 million cells per side, 64 MiB combined with captured inputs")
	}
	p := m.Profile
	format := strings.TrimPrefix(filepath.Ext(m.Input.File), ".")
	pin := &PackSource{SnapshotID: id, City: p.City, Publisher: m.Publisher, URL: m.Input.URL, AccessDate: m.AccessDate,
		SHA256: m.Input.SHA256, Bytes: int64(len(raw)), Latitude: p.Latitude, Longitude: p.Longitude, Date: p.Date}
	q := portals.Request{Portal: "pack", DatasetID: m.DatasetID, Columns: p.Columns}
	t := table{scope: Scope{Pack: pin, Portal: "pack", DatasetID: m.DatasetID, Title: p.Title, Mode: format, Query: q, Pages: []PageInfo{}, Complete: true}}
	for _, name := range p.Columns {
		t.fields = append(t.fields, Field{Name: name})
	}
	_, err = tabular.Visit(m, index, raw, func(cells []string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(t.rows) >= m.Counts.Rows {
			return fail("schema_changed", "pack file exceeds its verified row count")
		}
		r := make(Row, len(cells))
		for i, k := range p.Columns {
			if format == "geojson" && k == "geometry" {
				var g Row
				if cells[i] != "" {
					if err := json.Unmarshal([]byte(cells[i]), &g); err != nil {
						return fail("schema_changed", "invalid frozen feature geometry")
					}
					r[k] = g
				} else {
					r[k] = nil
				}
			} else {
				r[k] = cells[i]
			}
		}
		t.rows = append(t.rows, r)
		return nil
	})
	if err != nil {
		return table{}, err
	}
	t.scope.Rows = len(t.rows)
	return t, nil
}
