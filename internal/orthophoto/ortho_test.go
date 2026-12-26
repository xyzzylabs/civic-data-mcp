package orthophoto

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func coast() Area           { return Area{[]float64{430596, 4580829, 434404, 4582971}, crsMetres} }
func at(epoch string) Frame { return Frame{Area: coast(), Epoch: epoch, Width: 128, Height: 128} }
func date() time.Time       { return time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC) }
func requireCode(t *testing.T, err error, want string) {
	t.Helper()
	var e *snapshot.Error
	if !errors.As(err, &e) || e.Code != want {
		t.Fatalf("expected %s, got %v", want, err)
	}
}

func TestICGCRealProbes(t *testing.T) {
	path := os.Getenv("CIVIC_ORTHOPHOTO_FIXTURES")
	if path == "" {
		t.Skip("requires saved ICGC capabilities and probe PNGs")
	}
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(path, name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	layers, err := parseCatalog(read("capabilities.xml"), crsMetres)
	if err != nil {
		t.Fatal(err)
	}
	for _, epoch := range []string{"1983-1989", "1990", "1993", "2016", "2025"} {
		found := false
		for _, p := range layers {
			if p.Epoch == epoch && p.Resolution == "" {
				found = true
			}
		}
		if !found {
			t.Fatal(epoch)
		}
	}
	sea, err := inspectPNG(read("sea83.png"))
	if err != nil || sea.DataPixels == 0 || sea.Status == "uniform" {
		t.Fatal(sea, err)
	}
	blank, err := inspectPNG(read("empty.png"))
	if err != nil || blank.Status != "empty" {
		t.Fatal(blank, err)
	}
	t.Logf("%d visible epoch and detail layers. Coast %+v, open water %+v", len(layers), sea, blank)
}

func TestToolsAndBounds(t *testing.T) {
	tools := Online()
	if len(tools) != 2 || len(Offline()) != 1 {
		t.Fatal("missing tools")
	}
	root := t.TempDir()
	req := []byte(`{"bbox":[430596,4580829,434404,4582971],"epoch":"1983-1989","width":2048,"height":1152,"dry_run":true}`)
	raw, err := tools[1].Run(root, req)
	if err != nil {
		t.Fatal(err)
	}
	r := raw.(Receipt)
	if !r.DryRun || r.ID != "" || r.URL != endpoint+"REQUEST=GetMap&VERSION=1.3.0&SERVICE=WMS&CRS=EPSG:25831&BBOX=430596,4580829,434404,4582971&WIDTH=2048&HEIGHT=1152&LAYERS=ortofoto_blanc_i_negre_1983-1989&STYLES=&FORMAT=image/jpeg" {
		t.Fatal(r)
	}
	raw, err = tools[0].Run(root, []byte(`{"bbox":[2.1,41.2,2.2,41.3],"crs":"EPSG:4326","years":[1983,1990,2025],"dry_run":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := raw.(Page).Area.mapURL(r.Layer, 128, 128, true); !strings.Contains(got, "BBOX=41.2,2.1,41.3,2.2&") {
		t.Fatal(got)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatal(entries)
	}
	for _, bad := range []string{
		`{"bbox":[1,2],"dry_run":true}`,
		`{"bbox":[2.1,41.2,2.2,41.3],"crs":"EPSG:4326","url":"https://example.org/a","dry_run":true}`,
		`{"bbox":[430596,4580829,434404,4582971],"limit":7,"dry_run":true}`,
	} {
		if _, err := tools[0].Run(root, []byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
	f := at("1945-1946")
	_, err = f.validate()
	requireCode(t, err, "rights_unverified")
	for _, mutate := range []func(*Frame){
		func(f *Frame) { f.Width = 4097 },
		func(f *Frame) { f.Height = 0 },
		func(f *Frame) { f.Layer = "ortofoto_color_2025&STYLES=bad" },
		func(f *Frame) { f.Layer = "ortofoto_color_2016" },
		func(f *Frame) { f.CRS = "EPSG:9999" },
		func(f *Frame) { f.BBox[0] = math.NaN() },
		func(f *Frame) { f.BBox[2] = f.BBox[0] },
		func(f *Frame) { f.BBox[0] = 250000 },
	} {
		f := at("2025")
		mutate(&f)
		if _, err := f.validate(); err == nil {
			t.Fatal(f)
		}
	}
}

const capabilitiesXML = `<WMS_Capabilities version="1.3.0"><Capability><Layer>
<Name>icgc_orto_territorial</Name><CRS>EPSG:25831</CRS>
<Layer><Name>ortofoto_color_2025</Name></Layer>
<Layer><Name>ortofoto_blanc_i_negre_1983-1989</Name>
<Layer><Name>ortofoto_50cm_blanc_i_negre_1983</Name></Layer></Layer>
<Layer><Name>ortofoto_blanc_i_negre_1956-1957</Name></Layer>
<Layer><Name>ortofoto_color_vigent</Name></Layer>
<Layer><Name>ortofoto_infraroig_2025</Name></Layer>
</Layer></Capability></WMS_Capabilities>`

func probe(t *testing.T, columns int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 128, 128))
	for y := 0; y < 128; y++ {
		for x := 0; x < columns; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: byte(x), G: byte(y), A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func photo(t *testing.T, start byte, gradient bool) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 128, 128))
	for i := range img.Pix {
		img.Pix[i] = start
		if gradient {
			img.Pix[i] += byte(i % 128)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestDiscoveryAndCoverage(t *testing.T) {
	n := 0
	e := engine{now: date, read: func(ctx context.Context, u string, limit int64) ([]byte, error) {
		n++
		if u == capabilities {
			return []byte(capabilitiesXML), nil
		}
		if !strings.HasSuffix(u, "FORMAT=image/png&TRANSPARENT=TRUE") || limit != maxProbe {
			t.Fatal(u, limit)
		}
		switch {
		case strings.Contains(u, "1983-1989"):
			return probe(t, 64), nil
		case strings.Contains(u, "2025"):
			return probe(t, 128), nil
		case strings.Contains(u, "50cm"):
			return probe(t, 0), nil
		default:
			t.Fatalf("unexpected probe %s", u)
			return nil, nil
		}
	}}
	root := t.TempDir()
	q := Search{Area: coast(), Years: []int{1956, 1983, 2025}, Details: true, Limit: 3}
	for range 2 {
		out, err := e.search(t.Context(), root, q)
		if err != nil || n != 3 || out.Total != 4 || len(out.Rows) != 3 || out.Next == nil || *out.Next != 3 {
			t.Fatal(n, out, err)
		}
		a, b, c := out.Rows[0], out.Rows[1], out.Rows[2]
		if a.Coverage.Status != "restricted" || a.Probe != nil || !b.Mosaic || b.Start != 1983 || b.End != 1989 || b.Coverage.Status != "partial" || b.Coverage.DataPixels != 8192 || c.Coverage.Status != "empty" {
			t.Fatal(out)
		}
	}
	q.Offset = 3
	out, err := e.search(t.Context(), root, q)
	if err != nil || n != 4 || len(out.Rows) != 1 || out.Rows[0].Coverage.Status != "full" || out.Next != nil {
		t.Fatal(n, out, err)
	}
	q = Search{Area: coast(), Years: []int{1985}}
	out, err = e.search(t.Context(), root, q)
	if err != nil || out.Total != 1 || out.Rows[0].Epoch != "1983-1989" {
		t.Fatal(out, err)
	}
	if _, err := inspectPNG([]byte("<ServiceException/>")); err == nil {
		t.Fatal("XML treated as pixels")
	}
	if _, err := parseCatalog([]byte("<html/>"), crsMetres); err == nil {
		t.Fatal("unrecognized XML")
	}
}

func TestCaptureCacheAndOfflineComparison(t *testing.T) {
	count := 0
	e := engine{now: date, read: func(ctx context.Context, u string, limit int64) ([]byte, error) {
		if u == capabilities {
			return []byte(capabilitiesXML), nil
		}
		count++
		return photo(t, byte(count*20), true), nil
	}}
	root := t.TempDir()
	q := Request{Frame: at("1983-1989")}
	a, err := e.capture(t.Context(), root, q)
	if err != nil {
		t.Fatal(err)
	}
	hit, err := e.capture(t.Context(), root, q)
	if err != nil || hit.ID != a.ID || count != 1 {
		t.Fatal(hit, err)
	}
	q.Frame = at("2025")
	b, err := e.capture(t.Context(), root, q)
	if err != nil {
		t.Fatal(err)
	}
	q.Refresh = true
	v, err := e.capture(t.Context(), root, q)
	if err != nil || v.ID == b.ID || count != 3 {
		t.Fatal(v, err)
	}
	ids := Compare{IDs: []string{b.ID, a.ID}}
	out, err := compare(t.Context(), root, ids)
	if err != nil || out.Rows[0].ID != a.ID || len(out.Differences) != 1 {
		t.Fatal(out, err)
	}
	d := out.Differences[0]
	if d.Common != grid*grid || d.Luma == nil || math.Abs(*d.Luma-20) > 0.1 {
		t.Fatal(d)
	}
	_, err = compare(t.Context(), root, Compare{IDs: []string{v.ID, b.ID}})
	requireCode(t, err, "invalid_request")
	q.BBox[0]++
	moved, err := e.capture(t.Context(), root, q)
	if err != nil {
		t.Fatal(err)
	}
	_, err = compare(t.Context(), root, Compare{IDs: []string{a.ID, moved.ID}})
	requireCode(t, err, "invalid_request")
	if err := os.Remove(filepath.Join(root, a.Path)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, a.Path), []byte("altered"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = compare(t.Context(), root, ids)
	requireCode(t, err, "digest_mismatch")
	_, err = e.capture(t.Context(), root, Request{Frame: at("1983-1989")})
	requireCode(t, err, "digest_mismatch")
	if count != 4 {
		t.Fatalf("unexpected retry after bad digest")
	}
}

func TestImportAndRefusals(t *testing.T) {
	root := t.TempDir()
	f := at("1990")
	p, err := f.validate()
	if err != nil || p.Mosaic {
		t.Fatal(err)
	}
	b := photo(t, 22, true)
	path := filepath.Join(t.TempDir(), "photo.jpg")
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	pin := ImportRequest{Frame: f, AccessDate: "2026-12-25", SHA256: snapshot.Hash(b), SourceURL: f.url()}
	run := func(q ImportRequest, path string) (Receipt, error) {
		raw, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		return Import(t.Context(), root, path, bytes.NewReader(raw))
	}
	a, err := run(pin, path)
	if err != nil || a.Origin != "local_import" {
		t.Fatal(err)
	}
	e := engine{}
	hit, err := e.capture(t.Context(), root, Request{Frame: f})
	if err != nil || a.ID != hit.ID {
		t.Fatal(hit, err)
	}
	link := path + "-link"
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	_, err = run(pin, link)
	requireCode(t, err, "store_error")
	bad := pin
	bad.SourceURL = "https://example.org"
	_, err = run(bad, path)
	requireCode(t, err, "invalid_request")
	bad = pin
	bad.SHA256 = strings.Repeat("0", 64)
	_, err = run(bad, path)
	requireCode(t, err, "digest_mismatch")
	for _, v := range []byte{0, 80, 255} {
		b := photo(t, v, false)
		_, err := install(t.Context(), root, manifest{schema, f, "local_import", pin.AccessDate, snapshot.Hash(b)}, b)
		requireCode(t, err, "no_coverage")
	}
	f.Height++
	_, _, err = inspectJPEG(t.Context(), b, f)
	requireCode(t, err, "source_changed")
}

func TestMovedProbeFailsClosed(t *testing.T) {
	root := t.TempDir()
	reads := 0
	e := engine{now: date, read: func(ctx context.Context, u string, limit int64) ([]byte, error) {
		reads++
		return probe(t, 64), nil
	}}
	keep := func(b []byte) error { _, err := inspectPNG(b); return err }
	first := coast().mapURL("ortofoto_color_2025", 128, 128, true)
	other := coast().mapURL("ortofoto_color_1993", 128, 128, true)
	if _, err := e.cached(t.Context(), root, e.day(), first, maxProbe, keep); err != nil {
		t.Fatal(err)
	}
	cache := func(u string) string {
		return filepath.Join(root, folder, snapshot.Hash([]byte(e.day()+"\n"+u))+".cache")
	}
	if err := os.Rename(cache(first), cache(other)); err != nil {
		t.Fatal(err)
	}
	_, err := e.cached(t.Context(), root, e.day(), other, maxProbe, keep)
	requireCode(t, err, "digest_mismatch")
	if reads != 1 {
		t.Fatal("retried a changed probe")
	}
}
