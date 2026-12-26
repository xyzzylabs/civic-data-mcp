package sourcepack

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1" // Commons revision checksum
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/archiveimage"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/orthophoto"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func want(t *testing.T, err error, code string) {
	t.Helper()
	var e *snapshot.Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("want %s, got %v", code, err)
	}
}
func encoded(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	check(t, err)
	return b
}
func fixtureJPEG(t *testing.T, seed int) []byte {
	im := image.NewGray(image.Rect(0, 0, 96, 96))
	for n := range im.Pix {
		im.Pix[n] = byte(n * seed)
	}
	var out bytes.Buffer
	check(t, jpeg.Encode(&out, im, nil))
	return out.Bytes()
}

// Store the exact same synthetic publisher envelopes used by offline replay.
func metadata(t *testing.T, root, name string, b []byte, restricted bool) string {
	t.Helper()
	restriction := ""
	if restricted {
		restriction = "restricted"
	}
	data := fmt.Sprintf(`{"batchcomplete":true,"query":{"pages":[{"ns":6,"title":"File:%s.jpg","imageinfo":[{"mime":"image/jpeg","width":96,"height":96,"size":%d,"sha1":"%x","timestamp":"2020-03-01T00:00:00Z","url":"https://upload.wikimedia.org/wikipedia/commons/a/a0/%s.jpg","extmetadata":{"Artist":{"value":"Author\nInjected\u202e"},"DateTimeOriginal":{"value":"1910"},"LicenseShortName":{"value":"CC BY 4.0"},"LicenseUrl":{"value":"https://creativecommons.org/licenses/by/4.0/"},"License":{"value":"cc-by-4.0"},"Restrictions":{"value":"%s"}}}]}]}}`, name, len(b), sha1.Sum(b), name, restriction)
	return envelope(t, root, archiveimage.Search{Archive: "commons", Identifier: "File:" + name + ".jpg"}, data)
}

func envelope(t *testing.T, root string, q archiveimage.Search, data string) string {
	t.Helper()
	raw := encoded(t, struct {
		Schema string              `json:"schema"`
		Search archiveimage.Search `json:"search"`
		Data   []byte              `json:"data"`
		Access string              `json:"access_date"`
	}{"archive-images/v1", q, []byte(data), "2024-01-02"})
	id := snapshot.Hash(raw)
	dir := filepath.Join(root, "archive-images")
	check(t, os.MkdirAll(dir, 0700))
	check(t, os.WriteFile(filepath.Join(dir, id+".json"), raw, 0600))
	return id
}

func archive(t *testing.T, root string) archiveimage.Page {
	t.Helper()
	b := fixtureJPEG(t, 5)
	meta := metadata(t, root, "Port", b, false)
	file := filepath.Join(root, "port.jpg")
	check(t, os.WriteFile(file, b, 0600))
	request := fmt.Sprintf(`{"archive":"commons","identifier":"File:Port.jpg","metadata_capture_id":"%s","sha256":"%s","access_date":"2024-01-03"}`, meta, snapshot.Hash(b))
	p, err := archiveimage.Import(t.Context(), root, file, strings.NewReader(request))
	check(t, err)
	return p
}

func frame(t *testing.T, root string) orthophoto.Receipt {
	t.Helper()
	return frameFromJPEG(t, root, fixtureJPEG(t, 9))
}

func frameFromJPEG(t *testing.T, root string, b []byte) orthophoto.Receipt {
	t.Helper()
	file := filepath.Join(root, "coast.jpg")
	check(t, os.WriteFile(file, b, 0600))
	f := orthophoto.Frame{Area: orthophoto.Area{BBox: []float64{430596, 4580829, 434404, 4582971}}, Epoch: "1983-1989", Width: 96, Height: 96}
	res, err := orthophoto.Online()[1].Run(root, encoded(t, orthophoto.Request{Frame: f, DryRun: true}))
	check(t, err)
	r, err := orthophoto.Import(t.Context(), root, file, bytes.NewReader(encoded(t, orthophoto.ImportRequest{Frame: f, AccessDate: "2024-01-03", SHA256: snapshot.Hash(b), SourceURL: res.(orthophoto.Receipt).URL})))
	check(t, err)
	return r
}

func TestPackageReplay(t *testing.T) {
	root := t.TempDir()
	a := archive(t, root)
	f := frame(t, root)
	q := Request{Images: map[string]string{"port": a.ID, "port2": a.ID}, Orthophotos: map[string]string{"coast": f.ID}}
	value, err := Writer().Run(root, encoded(t, q))
	check(t, err)
	out := value.(Result)
	if out.Assets != 2 || out.Included != 3 || !out.Complete || out.Unresolved != 0 {
		t.Fatal(out)
	}
	raw, err := os.ReadFile(filepath.Join(root, out.Path))
	check(t, err)
	if snapshot.Hash(raw) != out.ID || int64(len(raw)) != out.Bytes {
		t.Fatal("wrong package pin")
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	check(t, err)
	if len(z.File) != 4 {
		t.Fatal("wrong member count")
	}
	members := map[string][]byte{}
	for _, v := range z.File {
		r, err := v.Open()
		check(t, err)
		members[v.Name], err = io.ReadAll(r)
		check(t, err)
		check(t, r.Close())
	}
	for _, row := range out.Items {
		if row.Asset != "assets/"+row.SHA+".jpg" || snapshot.Hash(members[row.Asset]) != row.SHA {
			t.Fatal(row)
		}
	}
	var m manifest
	check(t, json.Unmarshal(members["manifest.json"], &m))
	if m.Schema != schema || len(m.Items) != 3 || m.Items[0].Ortho == nil || !m.Items[0].Ortho.Mosaic || m.Items[0].Ortho.Path != m.Items[0].Asset || m.Items[1].Image == nil || m.Items[1].Image.Image.Path != m.Items[1].Asset {
		t.Fatal(m)
	}
	credits := string(members["CREDITS.txt"])
	for _, s := range []string{"1983-1989", f.Terms, f.URL, "Author", a.Image.URL, a.MetadataURL, a.SHA, "1910", "CC-BY-4.0", "2020-03-01T00:00:00Z", "operator_pinned_import"} {
		if !strings.Contains(credits, s) {
			t.Fatal(s, credits)
		}
	}
	if strings.Contains(credits, "\nInjected") || strings.Contains(credits, "\u202e") {
		t.Fatal("control sequence in credits")
	}
	replay, err := Reader().Run(root, encoded(t, Lookup{ID: out.ID}))
	check(t, err)
	if !reflect.DeepEqual(replay, value) {
		t.Fatal("replay changed")
	}
	reordered := Request{Items: []Pin{out.Items[2].Pin, out.Items[0].Pin, out.Items[1].Pin}}
	again, err := Writer().Run(root, encoded(t, reordered))
	check(t, err)
	if !reflect.DeepEqual(again, value) {
		t.Fatal("order affected package")
	}
	// An extra member or modified prefix cannot survive even with a new hash
	// and a valid comment containing every original pin.
	forged := append([]byte("foreign prefix"), raw...)
	id := snapshot.Hash(forged)
	check(t, os.WriteFile(filepath.Join(root, folder, id+".zip"), forged, 0600))
	_, err = read(t.Context(), root, Lookup{ID: id})
	want(t, err, "digest_mismatch")
	path := filepath.Join(root, f.Path)
	check(t, os.Chmod(path, 0600))
	check(t, os.WriteFile(path, []byte("altered"), 0600))
	_, err = read(t.Context(), root, Lookup{ID: out.ID})
	want(t, err, "digest_mismatch")
}

func TestUnresolvedAndRevocation(t *testing.T) {
	root := t.TempDir()
	a := archive(t, root)
	restricted := metadata(t, root, "Review", fixtureJPEG(t, 13), true)
	q := Request{Images: map[string]string{"port": a.ID, "review": restricted}}
	_, err := build(t.Context(), root, q)
	want(t, err, "rights_review_required")
	delete(q.Images, "review")
	q.Images["record"] = a.Metadata
	_, err = build(t.Context(), root, q)
	want(t, err, "metadata_only")
	entries, err := os.ReadDir(filepath.Join(root, folder))
	check(t, err)
	if len(entries) != 0 {
		t.Fatal("strict build left files")
	}
	q.Images["review"] = restricted
	q.Partial = true
	q.Missing = []string{"absent"}
	value, err := Writer().Run(root, encoded(t, q))
	check(t, err)
	out := value.(Result)
	if out.Included != 1 || out.Complete || out.Assets != 1 || out.Unresolved != 3 || out.Items[0].Status != "missing" {
		t.Fatal(out)
	}
	for _, item := range out.Items {
		if item.Status != "included" && (item.Asset != "" || item.Reason == "" || item.SHA != "") {
			t.Fatal(item)
		}
	}
	_, err = read(t.Context(), root, Lookup{ID: out.ID})
	check(t, err)
	delete(q.Images, "port")
	_, err = build(t.Context(), root, q)
	want(t, err, "no_eligible_assets")
	metadata(t, root, "Port", fixtureJPEG(t, 5), true)
	_, err = read(t.Context(), root, Lookup{ID: out.ID})
	want(t, err, "rights_conflict")
	q.Images["port"] = a.ID
	_, err = build(t.Context(), root, q)
	want(t, err, "rights_conflict")
}

func TestStoreAndInputGuards(t *testing.T) {
	root := t.TempDir()
	a := archive(t, root)
	q := Request{Images: map[string]string{"port": a.ID}}
	for _, bad := range []Request{
		{}, {Missing: []string{"absent"}}, {Images: map[string]string{"../port": a.ID}},
		{Images: q.Images, Orthophotos: q.Images}, {Images: q.Images, Partial: true, Missing: []string{"port"}},
		{Items: []Pin{{"key", "archive_image", "../store"}}},
	} {
		_, err := Writer().Run(root, encoded(t, bad))
		want(t, err, "invalid_request")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := build(ctx, root, q)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	out, err := build(t.Context(), root, q)
	check(t, err)
	target := filepath.Join(root, out.Path)
	check(t, os.Chmod(target, 0600))
	check(t, os.WriteFile(target, []byte("tampered"), 0600))
	_, err = build(t.Context(), root, q)
	want(t, err, "digest_mismatch")
	check(t, os.Remove(target))
	if err = os.Symlink(filepath.Join(root, a.Image.Path), target); err != nil {
		t.Skip("requires symbolic links")
	}
	_, err = build(t.Context(), root, q)
	want(t, err, "store_error")
	root2 := t.TempDir()
	check(t, os.Symlink(root, filepath.Join(root2, folder)))
	_, err = build(t.Context(), root2, q)
	want(t, err, "store_error")
}

func TestRealPackage(t *testing.T) {
	root, path := os.Getenv("CIVIC_SOURCEPACK_STORE"), os.Getenv("CIVIC_SOURCEPACK_REQUEST")
	if root == "" || path == "" {
		t.Skip("requires local real source captures and a selected pin list")
	}
	raw, err := os.ReadFile(path)
	check(t, err)
	var q Request
	check(t, json.Unmarshal(raw, &q))
	out, err := render(t.Context(), root, q, io.Discard)
	check(t, err)
	if out.Assets < 1 || out.Included+out.Unresolved != len(out.Items) {
		t.Fatal(out)
	}
	t.Logf("%s contains %d assets and %d unresolved items", out.ID, out.Assets, out.Unresolved)
}

func TestMinimizeSearchPageAndLimits(t *testing.T) {
	root := t.TempDir()
	a := archive(t, root)
	page := envelope(t, root, archiveimage.Search{Archive: "commons", Query: "Harbor", Page: 1, Limit: 2}, `{"batchcomplete":true,"query":{"pages":[{"ns":6,"title":"File:Unrelated.jpg","imageinfo":[{}]},{"ns":6,"title":"File:Elsewhere.jpg","imageinfo":[{}]}]}}`)
	q := Request{Images: map[string]string{"a": a.ID, "page": page}, Partial: true}
	m, out, err := prepare(t.Context(), root, q)
	check(t, err)
	if out.Unresolved != 1 || m.Items[1].Status != "metadata_only" || len(m.Items[1].Image.Rows) != 0 || bytes.Contains(encoded(t, m), []byte("Unrelated")) || m.Items[1].Image.SHA == "" {
		t.Fatal("unselected page contents escaped into a partial package")
	}
	q = Request{Images: map[string]string{}}
	for i := range maxItems {
		q.Images[fmt.Sprintf("frame%d", i)] = a.ID
	}
	value, err := Writer().Run(root, encoded(t, q))
	check(t, err)
	if v := value.(Result); v.Assets != 1 || v.Included != maxItems {
		t.Fatal(v)
	}
	q.Items = []Pin{{Key: "extra", Kind: "archive_image", ID: a.ID}}
	_, err = Writer().Run(root, encoded(t, q))
	want(t, err, "invalid_request")
	w := limitedWriter{Writer: io.Discard, written: maxZIP}
	_, err = w.Write([]byte("X"))
	want(t, err, "budget_exceeded")
}
