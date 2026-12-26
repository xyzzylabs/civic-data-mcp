package cadastre

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/publichttp"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func synthetic(t *testing.T, replace ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	out := zip.NewWriter(&buf)
	write := func(name, text string) {
		file, err := out.Create("A.ES.SDGC.BU." + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.Write([]byte(strings.NewReplacer(replace...).Replace(text))); err != nil {
			t.Fatal(err)
		}
	}
	write("MD.08900.xml", `<MD_Metadata><dateStamp><Date>2026-08-21</Date></dateStamp><identificationInfo><MD_DataIdentification><citation><CI_Citation><title><CharacterString>Buildings of 08900-BARCELONA (Barcelona)</CharacterString></title></CI_Citation></citation></MD_DataIdentification></identificationInfo></MD_Metadata>`)
	const start = `<gml:FeatureCollection xmlns:gml="http://www.opengis.net/gml/3.2" xmlns:bu="http://inspire.jrc.ec.europa.eu/schemas/bu-ext2d/2.0">`
	const end = `</gml:FeatureCollection>`
	const dates = `<dateOfConstruction><DateOfEvent><beginning>1910-01-01T00:00:00</beginning><end>1920-01-01T00:00:00</end></DateOfEvent></dateOfConstruction>`
	const patch = `<PolygonPatch><exterior><LinearRing><posList count="5" srsDimension="2">0 0 10 0 10 10 0 10 0 0</posList></LinearRing></exterior><interior><LinearRing><posList>2 2 2 8 8 8 8 2 2 2</posList></LinearRing></interior></PolygonPatch>`
	record := func(kind, id, other string, n int) string {
		return fmt.Sprintf(`<gml:featureMember><bu:%s gml:id="ES.SDGC.BU.%s">%s<geometry><BuildingGeometry><geometry><Surface srsName="urn:ogc:def:crs:EPSG::25831"><patches>%s</patches></Surface></geometry></BuildingGeometry></geometry></bu:%s></gml:featureMember>`, kind, id, other, strings.Repeat(patch, n), kind)
	}
	write("08900.building.gml", start+record("Building", "A", dates, 2)+record("Building", "B", "", 1)+end)
	parts := record("BuildingPart", "A_part1", "<numberOfFloorsAboveGround>2</numberOfFloorsAboveGround>", 1) + record("BuildingPart", "A_part2", "<numberOfFloorsAboveGround>0</numberOfFloorsAboveGround>", 1) + record("BuildingPart", "B_part1", "", 1)
	write("08900.buildingpart.gml", start+parts+end)
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func put(t *testing.T, root string) Receipt {
	t.Helper()
	raw := synthetic(t)
	file := filepath.Join(t.TempDir(), "example.zip")
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	pin := fmt.Sprintf(`{"municipality":"Barcelona","access_date":"2026-12-25","sha256":"%s"}`, snapshot.Hash(raw))
	r, err := Import(t.Context(), root, file, strings.NewReader(pin))
	if err != nil {
		t.Fatal(err)
	}
	if r.Buildings != 2 || r.Parts != 3 || r.Patches != 6 || r.Holes != 6 || r.Intervals != 1 || r.UnknownDates != 1 || r.ZeroFloors != 1 || r.UnknownFloors != 1 {
		t.Fatal(r)
	}
	return r
}

func TestMunicipalRead(t *testing.T) {
	root := t.TempDir()
	r := put(t, root)
	q := Request{ID: r.ID, Kind: "BuildingPart", CRS: r.CRS, BBox: []float64{3, 3, 7, 7}}
	find := func() Result {
		t.Helper()
		raw, _ := json.Marshal(q)
		got, err := Offline()[0].Run(root, raw)
		if err != nil {
			t.Fatal(err)
		}
		v := got.(Result)
		b, _ := json.Marshal(v)
		var x any
		if json.Unmarshal(b, &x) != nil {
			t.Fatal("invalid result")
		}
		output, err := Offline()[0].Output.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = output.Validate(x); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if find().Total != 0 {
		t.Fatal("matched interior hole")
	}
	q.BBox = []float64{8, 3, 9, 7}
	q.Positive = true
	out := find()
	if out.Total != 1 || out.Rows[0].ParentDate == nil || out.Rows[0].ParentDate.Status != "interval" || out.Rows[0].Date.Status != "unknown" || *out.Rows[0].Floors != 2 || len(out.Rows[0].Rings) != 2 {
		t.Fatal(out)
	}
	q.Filter = "first_vertex"
	if find().Total != 0 {
		t.Fatal("first vertex outside")
	}
	q = Request{ID: r.ID, Kind: "Building", Limit: 1}
	out = find()
	if out.Total != 3 || out.Features != 2 || out.Next == nil || *out.Next != 1 || out.Rows[0].Floors != nil {
		t.Fatal(out)
	}
	q.Offset = *out.Next
	if find().Rows[0].Number != 2 {
		t.Fatal("bad patch pagination")
	}
	q = Request{ID: r.ID, Kind: "BuildingPart", Offset: 1}
	out = find()
	if out.Rows[0].Floors == nil || *out.Rows[0].Floors != 0 || out.Rows[1].Floors != nil {
		t.Fatal(out)
	}
}

func TestPublisherAndReplay(t *testing.T) {
	root := t.TempDir()
	q := CaptureRequest{Municipality: "08900-BARCELONA", DryRun: true}
	raw := synthetic(t)
	calls := 0
	get := func(_ context.Context, u string, n int64) ([]byte, error) {
		if u != "https://www.catastro.hacienda.gob.es/INSPIRE/Buildings/08/08900-BARCELONA/A.ES.SDGC.BU.08900.zip" || n != maxZip {
			t.Fatal(u, n)
		}
		calls++
		return raw, nil
	}
	if _, err := Online()[0].Run(root, []byte(`{"municipality":"Barcelona","dry_run":true}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := capture(t.Context(), root, q, get); err != nil || calls > 0 {
		t.Fatal(err)
	}
	q.DryRun = false
	q.SHA = snapshot.Hash(raw)
	a, err := capture(t.Context(), root, q, get)
	if err != nil || calls != 1 || a.Origin != "publisher" {
		t.Fatal(a, err)
	}
	b, err := capture(t.Context(), root, q, get)
	if err != nil || a.ID != b.ID || calls != 1 {
		t.Fatal(b, err)
	}
	q.Refresh = true
	if _, err = capture(t.Context(), root, q, get); err != nil || calls != 2 {
		t.Fatal(err)
	}
	q.SHA = strings.Repeat("0", 64)
	if _, err = capture(t.Context(), root, q, get); err != mismatch {
		t.Fatal(err)
	}
	_, err = capture(t.Context(), root, q, func(context.Context, string, int64) ([]byte, error) {
		return nil, &publichttp.PortalLocation{URL: "https://example.org/untrusted"}
	})
	if err == nil || strings.Contains(err.Error(), "untrusted") {
		t.Fatal(err)
	}
}

func TestMalformedAndUnknown(t *testing.T) {
	for _, name := range []string{"", "Barcelona/", "https://example.org", "08900-A%2FB", "08900-A/../B", "08019"} {
		if _, err := plan(name); err == nil {
			t.Fatal(name)
		}
	}
	for _, pair := range [][2]string{{"25831", "4326"}, {"srsDimension=\"2\"", "srsDimension=\"3\""}, {"10 0 10", "NaN 0 10"}, {"0 10 0 0", "0 10 0 1"}, {"A_part2", "A_part1"}, {"08900-BARCELONA", "08900-WRONG"}, {"<numberOfFloorsAboveGround>0", "<numberOfFloorsAboveGround>-1"}} {
		p, _ := plan("Barcelona")
		if _, err := save(t.Context(), t.TempDir(), p, synthetic(t, pair[0], pair[1]), ""); err == nil {
			t.Fatal(pair)
		}
	}
	for _, s := range []string{"--01-01T00:00:00", "1-01-01T00:00:00", "1900-02-29T00:00:00", "not recorded"} {
		if period(s, s).Status != "invalid_or_incomplete" {
			t.Fatal(s)
		}
	}
	if period("1896-07-11T00:00:00", "1896-07-11T00:00:00").Status != "single" {
		t.Fatal("expected valid single date")
	}
}

func TestCorruptFilesAndFilters(t *testing.T) {
	for _, name := range []string{"source.zip", "patches.ndjson", "receipt.json"} {
		root := t.TempDir()
		r := put(t, root)
		for _, q := range []Request{{ID: r.ID, CRS: "EPSG:25830"}, {ID: r.ID, BBox: []float64{0, 0, 1, 1}}, {ID: r.ID, CRS: r.CRS, BBox: []float64{1, 1, 0, 0}}, {ID: r.ID, Offset: -1}, {ID: r.ID, Limit: 21}, {ID: "../.."}, {ID: r.ID, Filter: "first_vertex"}} {
			if _, err := Read(t.Context(), root, q); err == nil {
				t.Fatal(q)
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := Read(ctx, root, Request{ID: r.ID}); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		path := filepath.Join(root, "cadastre", r.ID, name)
		if err := os.WriteFile(path, []byte("altered"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Read(t.Context(), root, Request{ID: r.ID}); err != mismatch {
			t.Fatal(name, err)
		}
	}
}
