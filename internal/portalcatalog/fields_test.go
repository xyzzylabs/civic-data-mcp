package portalcatalog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func profileRows(t *testing.T, rows ...portaljoin.Row) Fields {
	t.Helper()
	p, err := Profile(portals.Result{Rows: rows, Datasets: []portals.Dataset{{}}})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFieldProfileTypesAndPrivacy(t *testing.T) {
	page := portals.Result{
		Request: portals.Request{Columns: []string{"mixed", "omitted"}, Filters: map[string]string{"mixed": "private filter"}},
		Datasets: []portals.Dataset{{Fields: []portals.Field{
			{Name: "lat"}, {Name: "lon"}, {Name: "year"},
			{Name: "mixed", Type: "text"}, {Name: "omitted"},
		}}},
		Rows: []portaljoin.Row{
			{"mixed": "private sample"}, {"mixed": "0003"}, {"mixed": json.Number("3")}, {"mixed": 1.5},
			{"mixed": false}, {"mixed": []any{"private list item"}}, {"mixed": portaljoin.Row{"private key": true}},
			{"mixed": nil}, {"mixed": " \n"}, {},
		},
	}
	p, err := Profile(page)
	if err != nil {
		t.Fatal(err)
	}
	want := []Column{
		{Name: "mixed", DeclaredType: "text", Missing: 3, ObservedTypes: map[string]int{
			"string": 2, "number": 2, "boolean": 1, "array": 1, "object": 1,
		}},
		{Name: "omitted", Missing: 10, ObservedTypes: map[string]int{}},
	}
	if !reflect.DeepEqual(p.Columns, want) || p.Space.Status != "unavailable" || p.Time.Status != "unavailable" {
		t.Fatal(p)
	}
	b, err := json.Marshal(p)
	if err != nil || strings.Contains(string(b), "private") || strings.Contains(string(b), "0003") {
		t.Fatal("profile contains sample values or filters", err)
	}
}

func TestFieldProfileJointCoverage(t *testing.T) {
	p := profileRows(t,
		portaljoin.Row{"year": 2025, "lat": 41.4, "lon": 2.2, "ine": "08019"},
		portaljoin.Row{"year": 2026, "lat": 41.4, "lon": 2.2, "ine": "invalid"},
		portaljoin.Row{"year": "bad", "lat": 41.4, "lon": 2.2, "ine": "08019"},
		portaljoin.Row{"year": 2025, "lat": 91, "lon": 2.2, "ine": "08019"},
		portaljoin.Row{"year": 2025, "lat": nil, "lon": 2.2, "ine": "08019"},
	)
	if p.Grain != "year" || p.Municipality.Selected == nil || p.Municipality.Selected.Invalid != 1 ||
		p.Space.Selected == nil || p.Space.Selected.Valid != 3 || p.Space.Selected.Invalid != 1 || p.Space.Selected.Missing != 1 ||
		p.Time.Selected == nil || p.Time.Selected.Invalid != 1 {
		t.Fatal(p)
	}
	if p.SpaceTimeRows != 2 || p.MunicipalityTimeRows != 3 || p.SpaceMunicipalityRows != 2 || p.AllRows != 1 {
		t.Fatal(p)
	}
	// A valid polygon and a clock on different rows cannot support a joint key.
	p = profileRows(t,
		portaljoin.Row{"geometry": "SRID=4326;POLYGON ((2 41, 3 41, 3 42, 2 41))"},
		portaljoin.Row{"timestamp": "2025-03-30T02:00:00Z"},
	)
	if p.Space.Selected == nil || p.Space.Selected.Kind != "wkt_polygon" || p.Grain != "hour" || p.SpaceTimeRows != 0 {
		t.Fatal(p)
	}
}

func TestFieldProfileGrainAndAmbiguity(t *testing.T) {
	p := profileRows(t,
		portaljoin.Row{"date": "2025-04-03T11:00:00Z"}, portaljoin.Row{"date": "2025-04"},
		portaljoin.Row{"date": "2025-02-31"}, portaljoin.Row{"date": ""},
	)
	if p.Grain != "month" || p.Time.Selected.Valid != 2 || p.Time.Selected.Missing != 1 || p.Time.Selected.Invalid != 1 {
		t.Fatal(p)
	}
	p = profileRows(t, portaljoin.Row{"any": 2025, "mes": "abril", "dia": 2, "lat": 41.2, "lon": 2.4})
	if p.Grain != "day" || p.SpaceTimeRows != 1 {
		t.Fatal(p)
	}
	p = profileRows(t, portaljoin.Row{"x": 2.3, "y": 41.4, "codi_municipi": "08019", "updated_at": "2025-04-01T10:00:00Z"})
	for _, a := range []portaljoin.Axis{p.Space, p.Time, p.Municipality} {
		if a.Status != "explicit_required" || a.Selected != nil {
			t.Fatal(a)
		}
	}
	if p.Grain != "" || p.Space.Candidates[0].Unresolved != 1 || p.MunicipalityTimeRows != 0 {
		t.Fatal(p)
	}
	p = profileRows(t, portaljoin.Row{"start_date": "2025-01-01", "end_date": "2025-02-01"})
	if p.Grain != "" || p.Time.Status != "ambiguous" {
		t.Fatal(p)
	}
}

func TestFieldProfileLimitsAndEmptyPage(t *testing.T) {
	if _, err := Profile(portals.Result{}); err == nil {
		t.Fatal("missing dataset accepted")
	}
	page := portals.Result{Datasets: []portals.Dataset{{Fields: []portals.Field{{Name: "year"}}}}}
	if p, err := Profile(page); err != nil || len(p.Columns) != 1 || p.Grain != "" || p.Time.Status != "no_usable_values" {
		t.Fatal(p, err)
	}
	r := portaljoin.Row{}
	for i := 0; i < 1024; i++ {
		r[fmt.Sprintf("key_%04d", i)] = i
	}
	page.Rows = []portaljoin.Row{r}
	if _, err := Profile(page); err == nil {
		t.Fatal("excessive union of fields accepted")
	}
}

func TestFieldProfileRealParity(t *testing.T) {
	root := os.Getenv("CIVIC_BULK_AUDIT")
	if root == "" {
		t.Skip("set CIVIC_BULK_AUDIT to the Barcelona table audit directory")
	}
	store := filepath.Join(root, "store")
	files, err := filepath.Glob(filepath.Join(store, "portal-pages", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatal("missing portal captures", err)
	}
	for _, file := range files {
		id := strings.TrimSuffix(filepath.Base(file), ".json")
		page, err := portals.Replay(t.Context(), store, portals.Lookup{ID: id})
		if err != nil {
			t.Fatal(err)
		}
		saved, err := portaljoin.Profile(t.Context(), store, portaljoin.ProfileRequest{CaptureIDs: []string{id}})
		if err != nil {
			t.Fatal(err)
		}
		got, err := Profile(page)
		if err != nil || len(got.Columns) != len(saved.Fields) || !reflect.DeepEqual(got.Space, saved.Space) || !reflect.DeepEqual(got.Time, saved.Time) || !reflect.DeepEqual(got.Municipality, saved.Municipality) {
			t.Fatalf("profile mismatch for capture %s (%v)", id, err)
		}
		for i, col := range got.Columns {
			total := col.Missing
			for _, n := range col.ObservedTypes {
				total += n
			}
			if total != len(page.Rows) || col.Name != saved.Fields[i].Name {
				t.Fatalf("inconsistent column %d for capture %s", i, id)
			}
		}
	}
	t.Logf("Compared %d saved pages with single-page profile_portal results", len(files))
}
