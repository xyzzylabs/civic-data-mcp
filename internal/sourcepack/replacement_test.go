package sourcepack

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/archiveimage"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestExplicitReplacementReplay(t *testing.T) {
	root := t.TempDir()
	a := archive(t, root)
	old := metadata(t, root, "Harbor", fixtureJPEG(t, 9), true)
	choice := Replacement{Key: "harbor", ImageID: a.ID, Rationale: "Another view from the same series. The camera faces west."}
	q := Request{Images: map[string]string{choice.Key: old}, Replacements: []Replacement{choice}}
	result, err := Writer().Run(root, encoded(t, q))
	check(t, err)
	out := result.(Result)
	if out.Replaced != 1 || out.Included != 1 || !out.Complete || out.Unresolved != 0 || out.Assets != 1 {
		t.Fatal(out)
	}
	included := out.Items[0]
	d := included.Replacement
	if included.ID != a.ID || included.Status != "included" || included.SHA != a.Image.SHA || included.RecordURL != a.Rows[0].RecordURL ||
		d == nil || d.OriginalID != old || d.OriginalStatus != "rights_review_required" || d.OriginalReason == "" || d.OriginalArchive != "commons" || d.OriginalIdentifier != "File:Harbor.jpg" ||
		d.OriginalRecordURL == "" || d.ImageID != a.ID || d.Rationale != choice.Rationale {
		t.Fatal(included, d)
	}
	z, err := zip.OpenReader(filepath.Join(root, out.Path))
	check(t, err)
	defer z.Close()
	if len(z.File) != 3 {
		t.Fatal("unexpected member count")
	}
	data, err := fs.ReadFile(z, included.Asset)
	check(t, err)
	if snapshot.Hash(data) != a.Image.SHA {
		t.Fatal("wrong asset")
	}
	raw, err := fs.ReadFile(z, "manifest.json")
	check(t, err)
	var m manifest
	check(t, json.Unmarshal(raw, &m))
	item := m.Items[0]
	if !reflect.DeepEqual(included, item.Item) || item.Excluded == nil || item.Excluded.Image != nil || item.Excluded.ID != old || item.Excluded.Rows[0].Eligible ||
		item.Image.ID != a.ID || item.Image.Image.Path != included.Asset {
		t.Fatal("wrong manifest evidence")
	}
	credits, err := fs.ReadFile(z, "CREDITS.txt")
	check(t, err)
	for _, s := range []string{d.OriginalRecordURL, d.OriginalID, d.OriginalIdentifier, d.OriginalStatus, d.OriginalReason, d.Rationale, d.ImageID, included.RecordURL, included.License} {
		if !bytes.Contains(credits, []byte(s)) {
			t.Fatal("missing replacement evidence", s)
		}
	}
	replay, err := Reader().Run(root, encoded(t, Lookup{ID: out.ID}))
	check(t, err)
	if !reflect.DeepEqual(result, replay) {
		t.Fatal("lost substitution on replay")
	}
	changedChoice := choice
	changedChoice.Rationale = "A separate shot of the same building."
	q.Replacements = []Replacement{changedChoice}
	other, err := build(t.Context(), root, q)
	check(t, err)
	if out.ID == other.ID {
		t.Fatal("rationale was not bound to the ZIP")
	}
	// The original record stays mandatory even though its bytes are excluded.
	check(t, os.WriteFile(filepath.Join(root, "archive-images", old+".json"), []byte("{}"), 0600))
	_, err = read(t.Context(), root, Lookup{ID: out.ID})
	want(t, err, "digest_mismatch")
}

func TestReplacementOrderPartialAndRevocation(t *testing.T) {
	root := t.TempDir()
	a := archive(t, root)
	old := metadata(t, root, "First", fixtureJPEG(t, 9), true)
	other := metadata(t, root, "Second", fixtureJPEG(t, 17), true)
	q := Request{
		Items:        []Pin{{"first", "archive_image", old}, {"second", "archive_image", other}, {"third", "archive_image", old}},
		Replacements: []Replacement{{"second", a.ID, "The second still uses a different view."}, {"first", a.ID, "A contextual photograph of the port."}},
	}
	_, err := build(t.Context(), root, q)
	want(t, err, "rights_review_required")
	q.Partial = true
	r, err := build(t.Context(), root, q)
	check(t, err)
	if r.Replaced != 2 || r.Included != 2 || r.Assets != 1 || r.Unresolved != 1 || r.Complete || r.Items[2].Replacement != nil || r.Items[2].ID != old || r.Items[0].Replacement.OriginalID != old || r.Items[1].Replacement.OriginalID != other {
		t.Fatal(r)
	}
	slices.Reverse(q.Replacements)
	slices.Reverse(q.Items)
	reordered, err := build(t.Context(), root, q)
	check(t, err)
	if !reflect.DeepEqual(r, reordered) {
		t.Fatal("input order affected replacement evidence")
	}
	checked, err := read(t.Context(), root, Lookup{ID: r.ID})
	check(t, err)
	if !reflect.DeepEqual(r, checked) {
		t.Fatal("replay changed partial package")
	}
	metadata(t, root, "Port", fixtureJPEG(t, 5), true)
	_, err = read(t.Context(), root, Lookup{ID: r.ID})
	want(t, err, "rights_conflict")
	_, err = build(t.Context(), root, q)
	want(t, err, "rights_conflict")
}

func TestReplacementGuards(t *testing.T) {
	root := t.TempDir()
	a := archive(t, root)
	old := metadata(t, root, "Harbor", fixtureJPEG(t, 9), true)
	other := metadata(t, root, "Other", fixtureJPEG(t, 17), true)
	multi := envelope(t, root, archiveimage.Search{Archive: "commons", Query: "Harbor", Page: 1, Limit: 2}, `{"batchcomplete":true,"query":{"pages":[{"ns":6,"title":"File:Unrelated.jpg","imageinfo":[{}]},{"ns":6,"title":"File:Elsewhere.jpg","imageinfo":[{}]}]}}`)
	summary := envelope(t, root, archiveimage.Search{Archive: "icgc", Query: "Harbor", Page: 1, Limit: 2}, `{"totalResults":1,"items":[{"collectionAlias":"port","itemId":"1","title":"Harbor"}]}`)
	q := Request{Images: map[string]string{"harbor": old}, Partial: true}
	choice := Replacement{"harbor", a.ID, "Different image from the same event."}
	for _, bad := range []Replacement{
		{"absent", a.ID, choice.Rationale},
		{"harbor", old, choice.Rationale},
		{"harbor", "../jpeg", choice.Rationale},
		{"harbor", a.ID, ""},
		{"harbor", a.ID, "     "},
		{"harbor", a.ID, "New\nCredit"},
		{"harbor", a.ID, "New\u2028Credit"},
		{"harbor", a.ID, "New\u202ECredit"},
		{"harbor", a.ID, strings.Repeat("x", maxRationale+1)},
	} {
		q.Replacements = []Replacement{bad}
		_, err := Writer().Run(root, encoded(t, q))
		want(t, err, "invalid_request")
	}
	q.Replacements = []Replacement{choice, choice}
	_, err := Writer().Run(root, encoded(t, q))
	want(t, err, "invalid_request")
	q.Replacements = []Replacement{choice}
	for _, pin := range []string{a.Metadata, a.ID, multi, summary} {
		q.Images["harbor"] = pin
		_, err := Writer().Run(root, encoded(t, q))
		want(t, err, "invalid_request")
	}
	q.Images = nil
	q.Missing = []string{"harbor"}
	_, err = Writer().Run(root, encoded(t, q))
	want(t, err, "invalid_request")
	q.Missing = nil
	q.Orthophotos = map[string]string{"harbor": frame(t, root).ID}
	_, err = Writer().Run(root, encoded(t, q))
	want(t, err, "invalid_request")
	q.Orthophotos = nil
	q.Images = map[string]string{"harbor": old, "valid": a.ID}
	// Partial mode permits unresolved originals, never unverified replacements.
	q.Replacements[0].ImageID = a.Metadata
	_, err = Writer().Run(root, encoded(t, q))
	want(t, err, "metadata_only")
	q.Replacements[0].ImageID = other
	_, err = Writer().Run(root, encoded(t, q))
	want(t, err, "rights_review_required")
}

func TestExcludedFileAliases(t *testing.T) {
	for _, test := range []struct {
		name string
		seed int
	}{{"Port", 9}, {"port", 12}, {"Different", 5}} {
		root := t.TempDir()
		a := archive(t, root)
		old := metadata(t, root, test.name, fixtureJPEG(t, test.seed), true)
		_, err := build(t.Context(), root, Request{Images: map[string]string{"harbor": old}, Replacements: []Replacement{{"harbor", a.ID, "Not the same record."}}, Partial: true})
		want(t, err, "rights_conflict")
	}
	x := archiveimage.Page{Archive: "commons", Rows: []archiveimage.Record{{Identifier: "File:Our_Port.jpg"}}}
	y := archiveimage.Page{Archive: "commons", Rows: []archiveimage.Record{{Identifier: "File:Our Port.jpg"}}}
	if !sameRecord(&x, &y) {
		t.Fatal("Commons title alias")
	}
	for _, derived := range []archiveimage.Record{
		{Description: "Crop of Our Port.jpg"},
		{Attribution: "https://commons.wikimedia.org/wiki/File%3AOur_Port.jpg"},
		{Title: "Derived from Our Port.jpg (edited)"},
	} {
		z := archiveimage.Page{Archive: "mdc", Rows: []archiveimage.Record{derived}}
		if !sameRecord(&x, &z) {
			t.Fatal("missed derivative", derived)
		}
	}
	// Even a second archive without a publisher checksum cannot smuggle
	// excluded identical bytes through a different submitted label.
	root := t.TempDir()
	a := archive(t, root)
	f := frame(t, root)
	old := metadata(t, root, "Coast", fixtureJPEG(t, 9), true)
	_, err := build(t.Context(), root, Request{Images: map[string]string{"coast": old}, Orthophotos: map[string]string{"frame": f.ID}, Replacements: []Replacement{{"coast", a.ID, "Another coastal photograph."}}})
	want(t, err, "rights_conflict")
}
