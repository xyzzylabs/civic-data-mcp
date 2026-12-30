package resources

import (
	"fmt"
	"slices"
	"testing"
)

func TestSpatialAlternatives(t *testing.T) {
	file := func(id, name, kind string) Resource {
		return Resource{ID: id, Name: name, URL: "https://data.example.org/" + id, Kind: kind}
	}
	idx := manifest(file("new", "Blocks.GeoJSON", "other"), file("earlier", "2020_blocks.geojson", "other"), file("other", "blocks.csv", "csv"))
	old := Dataset{ID: "facilities", Identifier: "record", Title: "Public spaces"}
	for i, ext := range []string{"shp", "dbf", "shx", "prj", "zip"} {
		kind := "other"
		if ext == "zip" {
			kind = "zip"
		}
		old.Resources = append(old.Resources, file(fmt.Sprintf("old%d", i), "BLOCKS."+ext, kind))
	}
	idx.Catalogs = append(idx.Catalogs, Catalog{Role: "national", ID: "listing", AccessDate: day, Datasets: []Dataset{old}})
	for _, tc := range []struct {
		name   string
		change func(*Index)
		want   []string
	}{
		{"complete family", func(*Index) {}, []string{"new"}},
		{"unrelated identifier", func(i *Index) { i.Catalogs[1].Datasets[0].Identifier = "elsewhere" }, nil},
		{"different edition", func(i *Index) { i.Catalogs[0].Datasets[0].Resources[0].Name = "2021_blocks.geojson" }, nil},
		{"ambiguous", func(i *Index) {
			d := &i.Catalogs[0].Datasets[0]
			d.Resources = append(d.Resources, file("another", "blocks.geojson", "other"))
		}, []string{"another", "new"}},
		{"no geometry", func(i *Index) { i.Catalogs[1].Datasets[0].Resources[0].Name = "elsewhere.shp" }, nil},
		{"wrong kind", func(i *Index) { i.Catalogs[0].Datasets[0].Resources[0].Kind = "pdf" }, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := idx
			i.Catalogs = slices.Clone(idx.Catalogs)
			for n := range i.Catalogs {
				c := &i.Catalogs[n]
				c.Datasets = slices.Clone(c.Datasets)
				c.Datasets[0].Resources = slices.Clone(c.Datasets[0].Resources)
			}
			tc.change(&i)
			root, id := fixture(t, i)
			out, err := audit(t.Context(), root, AuditQuery{IndexID: id, DatasetID: "facilities", ChangesOnly: true})
			if err != nil || len(out.Rows) != 5 {
				t.Fatal(err, out)
			}
			for _, row := range out.Rows {
				f := row.File
				if f.CanAcquire || f.Capture != nil || !slices.Equal(f.CandidateIDs, tc.want) || (len(tc.want) > 0) != (f.CandidateBasis == "shapefile_to_geojson") {
					t.Fatalf("unexpected suggestion %+v", f)
				}
			}
		})
	}
}

func TestSpatialNameDoesNotGrantPriorityOverExactMatch(t *testing.T) {
	original := Resource{ID: "original", Kind: "other", Name: "grid.shp", URL: "https://example.org/1"}
	idx := manifest(original, Resource{ID: "variant", Kind: "other", Name: "grid.geojson", URL: "https://example.org/2"})
	idx.Catalogs = append(idx.Catalogs, Catalog{Role: "regional", ID: "regional", AccessDate: day, Datasets: []Dataset{{ID: "facilities", Identifier: "record", Title: "Grid", Resources: []Resource{
		{ID: "a", Kind: "other", Name: "grid.shp", URL: "https://example.org/3"},
		{ID: "b", Kind: "other", Name: "grid.dbf", URL: "https://example.org/4"},
		{ID: "c", Kind: "other", Name: "grid.shx", URL: "https://example.org/5"},
	}}}})
	root, id := fixture(t, idx)
	out, err := audit(t.Context(), root, AuditQuery{IndexID: id, DatasetID: "facilities", ChangesOnly: true})
	if err != nil || len(out.Rows) != 3 || out.Rows[0].File.CandidateBasis != "" || !slices.Equal(out.Rows[0].File.CandidateIDs, []string{"original"}) {
		t.Fatal(err, out)
	}
}
