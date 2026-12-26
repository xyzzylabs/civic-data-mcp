package archiveimage

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestInventoryAndCompetingClaims(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	q := Search{Archive: "commons", Identifier: "File:City harbor.jpg"}
	jpeg := jpegBytes(t)
	raw := commonsMetadata(jpeg)
	metadata, err := save(ctx, root, entry{Schema: version, Search: &q, Data: raw, Access: today()})
	if err != nil {
		t.Fatal(err)
	}
	c := Capture{Archive: "commons", Identifier: q.Identifier, Metadata: metadata.ID}
	p, err := resolve(ctx, root, c)
	if err != nil {
		t.Fatal(err)
	}
	file, err := install(ctx, root, c, p, jpeg, today(), false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Inventory(ctx, root)
	if err != nil || len(got) != 2 || got[0].ID >= got[1].ID || !slices.ContainsFunc(got, func(p Page) bool { return reflect.DeepEqual(p, file) }) {
		t.Fatal(got, err)
	}
	if err := CheckRights(ctx, root, []Page{file}); err != nil {
		t.Fatal(err)
	}
	data, err := VerifiedBytes(root, *file.Image)
	if err != nil || !bytes.Equal(data, jpeg) {
		t.Fatal(err)
	}
	img := *file.Image
	img.Path = "../other.jpg"
	if _, err := VerifiedBytes(root, img); err == nil {
		t.Fatal("escaped store")
	}
	img = *file.Image
	img.Bytes++
	if _, err := VerifiedBytes(root, img); err == nil {
		t.Fatal("wrong byte count")
	}
	revised := bytes.Replace(raw, []byte(`"Restrictions":{"value":""}`), []byte(`"Restrictions":{"value":"restricted"}`), 1)
	if _, err := save(ctx, root, entry{Schema: version, Search: &q, Data: revised, Access: today()}); err != nil {
		t.Fatal(err)
	}
	var status *snapshot.Error
	if err := CheckRights(ctx, root, []Page{file}); !errors.As(err, &status) || status.Code != "rights_conflict" {
		t.Fatal(err)
	}
	c.DryRun = true
	if _, err := capture(ctx, root, c); !errors.As(err, &status) || status.Code != "rights_conflict" {
		t.Fatal("pinned acquisition must fail before fetching", err)
	}
	if _, err := Read(ctx, root, file.ID); err != nil {
		t.Fatal("pinned record is still replayable", err)
	}
	path := filepath.Join(root, file.Image.Path)
	if err := os.Rename(path, path+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".real", path); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifiedBytes(root, *file.Image); err == nil {
		t.Fatal("accepted JPEG symlink")
	}
	if _, err := Inventory(ctx, root); err == nil {
		t.Fatal("accepted JPEG symlink")
	}
}

func TestRightsConflictScope(t *testing.T) {
	r := Record{Identifier: "File:City harbor.jpg", License: "CC-BY-4.0", Author: "Photographer", Eligible: true}
	digest := snapshot.Hash([]byte("original"))
	p := Page{Archive: "commons", Rows: []Record{r}, Image: &Image{SHA: digest}}
	q := Page{Archive: "icgc", Rows: []Record{{Identifier: "map:4", License: r.License, Author: r.Author, Eligible: true}}, Image: &Image{SHA: digest}}
	total := 1
	listing := Page{Archive: "icgc", PublisherTotal: &total, Rows: []Record{{Identifier: "map:4"}}}
	unrelated := Page{Archive: "mdc", Rows: []Record{{Identifier: "map:4"}}}
	pages := []Page{p, q, listing, unrelated}
	if c := Conflicts(pages); len(c) != 0 {
		t.Fatal(c)
	}
	for _, change := range []Record{
		{Identifier: "File:City_harbor.jpg"},
		{Identifier: r.Identifier, License: "CC0-1.0", Eligible: true},
		{Identifier: r.Identifier, License: r.License, Author: "Another author", Eligible: true},
	} {
		c := Conflicts(append(pages, Page{Archive: "commons", Rows: []Record{change}}))
		if !c["commons/"+r.Identifier] || !c["icgc/map:4"] || c["mdc/map:4"] {
			t.Fatal(change, c)
		}
	}
	p.Rows[0].PublisherSHA1 = strings.Repeat("a", 40)
	alias := Page{Archive: "commons", Rows: []Record{{Identifier: "File:Alternate title.jpg", PublisherSHA1: p.Rows[0].PublisherSHA1}}}
	if c := Conflicts(append(pages, alias)); !c["commons/"+r.Identifier] || !c["icgc/map:4"] {
		t.Fatal(c)
	}
}

func TestInventoryCancellationAndBounds(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Inventory(ctx, root); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	p, err := Discover(t.Context(), root, Search{Archive: "commons", Query: "Barcelona", DryRun: true})
	if err != nil || !p.DryRun {
		t.Fatal(err)
	}
	if pages, err := Inventory(t.Context(), root); err != nil || len(pages) > 0 {
		t.Fatal(pages, err)
	}
	if err := os.Mkdir(filepath.Join(root, folder), 0700); err != nil {
		t.Fatal(err)
	}
	for i := range 513 {
		if err := os.WriteFile(filepath.Join(root, folder, snapshot.Hash([]byte{byte(i), byte(i >> 8)})+".jpg"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var status *snapshot.Error
	if _, err := Inventory(t.Context(), root); !errors.As(err, &status) || status.Code != "budget_exceeded" {
		t.Fatal(err)
	}
}

func TestSavedInventory(t *testing.T) {
	root := os.Getenv("CIVIC_ARCHIVE_IMAGE_STORE")
	if root == "" {
		t.Skip("requires saved archive images and descriptions")
	}
	ctx := t.Context()
	pages, err := Inventory(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	var files []Page
	for i, p := range pages {
		if i != 0 && pages[i-1].ID >= p.ID {
			t.Fatal("unordered inventory")
		}
		replayed, err := Read(ctx, root, p.ID)
		if err != nil || !reflect.DeepEqual(replayed, p) {
			t.Fatal(p.ID, err)
		}
		if p.Image == nil {
			continue
		}
		files = append(files, p)
		if _, err := VerifiedBytes(root, *p.Image); err != nil {
			t.Fatal(err)
		}
	}
	if len(files) == 0 {
		t.Fatal("missing verified images")
	}
	if err := CheckRights(ctx, root, files); err != nil {
		t.Fatal(err)
	}
	t.Logf("verified %d receipts including %d saved images", len(pages), len(files))
}
