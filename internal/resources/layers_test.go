package resources

import (
	"github.com/peterstace/simplefeatures/geom"
	"github.com/xyzzylabs/civic-data-mcp/internal/fileprobe"
	"reflect"
	"testing"
)

func fixtureLayer(t *testing.T, wkts ...string) layerData {
	t.Helper()
	s := fileprobe.LayerSample{Layer: "sample", Kind: "features", EPSG: 25831, Columns: []string{"name", "empty", "n"}}
	for i, wkt := range wkts {
		g, err := geom.UnmarshalWKT(wkt, geom.NoValidate{})
		if err != nil {
			t.Fatal(err)
		}
		s.Features = append(s.Features, fileprobe.Feature{ID: int64(i + 1), WKB: g.AsBinary(), Values: map[string]any{"name": "É", "empty": nil, "n": int64(0)}})
	}
	return describeLayer(s)
}

func TestLayerPage(t *testing.T) {
	ctx := t.Context()
	s := fixtureLayer(t, "POINT(0 0)", "POINT(1 1)")
	a, e := layerPage(ctx, s, LayerQuery{Limit: 1})
	if e != nil || a.Next == nil || *a.Next != 1 || a.Rows[0].WKT != "POINT(0 0)" || len(a.Rows[0].GeometrySHA) != 64 || !reflect.DeepEqual(s.sample.Features[0].Values, a.Rows[0].Values) {
		t.Fatal(a, e)
	}
	b, e := layerPage(ctx, s, LayerQuery{Offset: 1, OmitGeometry: true, Columns: []string{"n"}})
	if e != nil || b.Next != nil || b.Rows[0].WKT != "" || len(b.Rows[0].Values) != 1 || b.Rows[0].ID != "2" || b.Rows[0].Values["n"] != int64(0) {
		t.Fatal(b, e)
	}
	if scalar(int64(1<<53)) != "9007199254740992" {
		t.Fatal("unsafe integer")
	}
	for _, q := range []LayerQuery{{Offset: -1}, {Columns: []string{}}, {Columns: []string{"unknown"}}, {Columns: []string{"n", "n"}}, {Limit: 21}} {
		if _, e := layerPage(ctx, s, q); e == nil {
			t.Fatal(q)
		}
	}
}
func TestJoinLayerBoundaries(t *testing.T) {
	ctx := t.Context()
	a := fixtureLayer(t, "POLYGON((0 0,10 0,10 10,0 10,0 0),(3 3,3 7,7 7,7 3,3 3))")
	b := fixtureLayer(t, "POINT(0 5)", "POINT(2 2)", "POINT(5 5)", "POINT(13 5)")
	for op, count := range map[string]int{"intersects": 2, "covers": 2, "contains": 1, "touches": 1, "overlaps": 0} {
		got, e := matchLayers(ctx, a, b, JoinLayersQuery{Predicate: op, Limit: 1})
		if e != nil || got.Total != count || (count > 1) != (got.Next != nil) {
			t.Fatal(op, got, e)
		}
	}
	for op, count := range map[string]int{"within": 1, "covered_by": 2} {
		got, e := matchLayers(ctx, b, a, JoinLayersQuery{Predicate: op})
		if e != nil || got.Total != count {
			t.Fatal(op, got, e)
		}
	}
	q := JoinLayersQuery{Predicate: "within_distance", Radius: 3, Offset: 2, RightColumns: []string{"name"}}
	got, e := matchLayers(ctx, a, b, q)
	if e != nil || got.Total != 4 || *got.Matches[0].Distance != 2 || *got.Matches[1].Distance != 3 || got.Matches[1].RightValues["name"] != "É" || len(got.Matches[1].LeftValues) != 0 {
		t.Fatal(got, e)
	}
	b.info.EPSG = 4326
	if _, e := matchLayers(ctx, a, b, q); e == nil {
		t.Fatal("different CRS")
	}
	a.info.EPSG = 4326
	if _, e := matchLayers(ctx, a, b, q); e == nil {
		t.Fatal("angular distance")
	}
	a.info.EPSG, b.info.EPSG = 0, 0
	if _, e := matchLayers(ctx, a, b, JoinLayersQuery{Predicate: "intersects"}); e == nil {
		t.Fatal("unknown CRS")
	}
}
func TestLayerInvalidTopology(t *testing.T) {
	a := fixtureLayer(t, "POINT(0 0)")
	b := fixtureLayer(t, "POLYGON((0 0,2 2,0 2,2 0,0 0))", "POINT(0 0)")
	q := JoinLayersQuery{Predicate: "intersects"}
	if _, e := matchLayers(t.Context(), a, b, q); e == nil {
		t.Fatal("invalid polygon")
	}
	q.SkipInvalid = true
	got, e := matchLayers(t.Context(), a, b, q)
	if e != nil || got.Total != 1 || got.Matches[0].Right != "2" || !reflect.DeepEqual(got.RightExcluded, []string{"1"}) {
		t.Fatal(got, e)
	}
}
