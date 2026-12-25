package bundle

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/layers"
	"github.com/xyzzylabs/civic-data-mcp/internal/service"
)

func TestBarcelonaReplay(t *testing.T) {
	root := os.Getenv("CIVIC_VERSION_STORE")
	if root == "" {
		t.Skip("set CIVIC_VERSION_STORE to the local Barcelona store with the audited annual gauge inventories")
	}
	ss, err := snapshot.List(root)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, s := range ss {
		if !s.Source.Input.Synthetic {
			ids[s.Source.Input.File] = s.ID
		}
	}
	q := service.DiffRequest{BeforeID: ids["2024_aforament_descripcio.csv"], AfterID: ids["2025_aforament_descripcio.csv"], KeyColumns: []string{"Id_aforament"}}
	for _, trim := range []bool{false, true} {
		q.TrimKeySpace = trim
		d, err := service.DiffVersions(root, q)
		if err != nil {
			t.Fatal(err)
		}
		// Independent CSV DictReader comparison of the two pinned inventories.
		want := [4]int{636, 593, 127, 118}
		if trim {
			want = [4]int{55, 12, 507, 319}
		}
		r := d.Rows
		if d.Relationship != "different_editions" || d.TotalRowsDelta != 43 || r == nil || r.Modified == nil || [4]int{r.Added, r.Removed, *r.Modified, r.Unchanged} != want {
			t.Fatal(d, r)
		}
		t.Logf("%s -> %s trim=%t added=%d removed=%d modified=%d unchanged=%d", d.Before.File, d.After.File, trim, r.Added, r.Removed, *r.Modified, r.Unchanged)
		roundTrip(t, root, d.EvidenceID, 2)
	}
	t.Run("join_sources", func(t *testing.T) {
		path := os.Getenv("CIVIC_VERSION_JOIN")
		if path == "" {
			t.Skip("set CIVIC_VERSION_JOIN to the local join_sources request JSON file")
		}
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var q layers.Request
		if err = json.Unmarshal(body, &q); err != nil {
			t.Fatal(err)
		}
		result, err := service.JoinSources(root, q)
		if err != nil {
			t.Fatal(err)
		}
		t.Log("join_sources", q.Start, q.End, q.Grain)
		roundTrip(t, root, result.EvidenceID, len(q.IDs))
	})
}

// TestBarcelonaEditions exercises every pair of local editions of each
// Barcelona dataset. The optional store is read-only and can be large.
func TestBarcelonaEditions(t *testing.T) {
	root := os.Getenv("CIVIC_VERSION_STORE")
	if root == "" {
		t.Skip("set CIVIC_VERSION_STORE to exercise local edition pairs")
	}
	ss, err := snapshot.List(root)
	if err != nil {
		t.Fatal(err)
	}
	slices.SortStableFunc(ss, func(a, b snapshot.Snapshot) int { return strings.Compare(a.Source.Input.File, b.Source.Input.File) })
	var info, status string
	for i, a := range ss {
		if a.Source.Input.Synthetic || a.Source.Profile != nil {
			continue
		}
		switch a.Source.Input.File {
		case "2025_04_Abril_BicingNou_INFORMACIO.7z":
			info = a.ID
		case "2025_04_Abril_BicingNou_ESTACIONS.7z":
			status = a.ID
		}
		for _, b := range ss[i+1:] {
			if b.Source.Input.Synthetic || b.Source.Profile != nil || b.Source.DatasetID != a.Source.DatasetID || b.Source.Publisher != a.Source.Publisher {
				continue
			}
			d, err := service.DiffVersions(root, service.DiffRequest{BeforeID: a.ID, AfterID: b.ID})
			meta := func(s snapshot.Snapshot) bool {
				return s.Source.Parser == "native-ckan/v1" || s.Source.Parser == "native-socrata/v1"
			}
			if meta(a) != meta(b) {
				if err == nil {
					t.Fatal("paired catalogue and observations", a.ID, b.ID)
				}
				t.Logf("%s -> %s refused catalogue/observation mismatch", a.Source.Input.File, b.Source.Input.File)
				continue
			}
			if err != nil {
				t.Fatal(a.Source.Input.File, b.Source.Input.File, err)
			}
			if d.TotalRowsDelta != b.Source.Clock.Total-a.Source.Clock.Total || d.SameSourceBytes != (a.Source.Input.SHA256 == b.Source.Input.SHA256) {
				t.Fatal(d)
			}
			if r := d.Rows; r != nil {
				if r.Added+r.Unchanged != d.After.TotalRows || r.Removed+r.Unchanged != d.Before.TotalRows || d.SameSourceBytes && (r.Removed != 0 || r.Added != 0) {
					t.Fatal(d, r)
				}
				t.Logf("%s -> %s %s removed=%d added=%d unchanged=%d", d.Before.File, d.After.File, d.Mode, r.Removed, r.Added, r.Unchanged)
			} else {
				t.Logf("%s -> %s %s total rows delta=%d", d.Before.File, d.After.File, d.Mode, d.TotalRowsDelta)
			}
		}
	}
	if info != "" && status != "" {
		h, err := service.GetHistory(root, service.HistoryRequest{SnapshotID: info, StatusID: status, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		t.Log("get_station_history with status")
		roundTrip(t, root, h.EvidenceID, 2)
	}
}
