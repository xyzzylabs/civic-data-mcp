package sourcepack

import (
	"archive/zip"
	"bytes"
	"crypto/sha1" // Commons revision checksum
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/archiveimage"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Construct an offline handoff from synthetic captures using the production ZIP writer and verifier.
func handoffFixture(t *testing.T) ([]byte, []byte) {
	t.Helper()
	root := t.TempDir()
	// JPEG encoders can emit different bytes for the same pixels. Keep the
	// original inputs stable and regenerate every downstream artifact.
	fixture := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("testdata", "handoff", name+".jpg"))
		check(t, err)
		return b
	}
	pin := func(name string, restricted bool) string {
		b := fixture(name)
		title := "File:Synthetic_" + name + ".jpg"
		restriction := ""
		if restricted {
			restriction = "restricted"
		}
		data := fmt.Sprintf(`{"batchcomplete":true,"query":{"pages":[{"ns":6,"title":"%s","imageinfo":[{"mime":"image/jpeg","width":96,"height":96,"size":%d,"sha1":"%x","timestamp":"2020-03-01T00:00:00Z","url":"https://upload.wikimedia.org/wikipedia/commons/a/a0/Synthetic_%s.jpg","extmetadata":{"Artist":{"value":"Synthetic fixture"},"DateTimeOriginal":{"value":"1910"},"LicenseShortName":{"value":"CC BY 4.0"},"LicenseUrl":{"value":"https://creativecommons.org/licenses/by/4.0/"},"License":{"value":"cc-by-4.0"},"Restrictions":{"value":"%s"}}}]}]}}`, title, len(b), sha1.Sum(b), name, restriction)
		meta := envelope(t, root, archiveimage.Search{Archive: "commons", Identifier: title}, data)
		if restricted {
			return meta
		}
		file := filepath.Join(root, name+".jpg")
		check(t, os.WriteFile(file, b, 0600))
		req := encoded(t, map[string]string{"archive": "commons", "identifier": title, "metadata_capture_id": meta, "sha256": snapshot.Hash(b), "access_date": "2024-01-03"})
		p, err := archiveimage.Import(t.Context(), root, file, bytes.NewReader(req))
		check(t, err)
		return p.ID
	}
	coast := frameFromJPEG(t, root, fixture("Coast"))
	q := Request{
		Orthophotos:  map[string]string{"coast-opening": coast.ID, "coast-return": coast.ID},
		Images:       map[string]string{"harbor": pin("Harbor", true), "quay": pin("Quay", true)},
		Replacements: []Replacement{{Key: "harbor", ImageID: pin("Port", false), Rationale: "A different view of the same harbor."}},
		Partial:      true,
	}
	out, err := build(t.Context(), root, q)
	check(t, err)
	verified, err := Verify(t.Context(), root, out.ID)
	check(t, err)
	if verified.Included != 3 || verified.Assets != 2 || verified.Replaced != 1 || verified.Unresolved != 1 || verified.Complete {
		t.Fatal("unexpected handoff inventory", verified)
	}
	z, err := zip.OpenReader(filepath.Join(root, out.Path))
	check(t, err)
	defer z.Close()
	raw, err := fs.ReadFile(z, "manifest.json")
	check(t, err)
	exportDir := filepath.Join(t.TempDir(), "pair")
	proof, err := ExportHandoff(t.Context(), root, exportDir, bytes.NewReader(encoded(t, Lookup{ID: verified.ID})))
	check(t, err)
	pair, err := os.ReadDir(exportDir)
	check(t, err)
	actual, err := os.ReadFile(filepath.Join(exportDir, "manifest.json"))
	check(t, err)
	if len(pair) != 2 || !bytes.Equal(actual, raw) || proof.Package != out.ID || proof.SHA != snapshot.Hash(raw) {
		t.Fatal("export must preserve the exact manifest for every label")
	}
	receipt, err := json.MarshalIndent(map[string]string{
		"schema":           "civic-source-handoff/v1",
		"package_id":       verified.ID,
		"manifest_sha256":  snapshot.Hash(raw),
		"producer_version": "0.55.0",
		"verified_at":      "2026-01-15T12:00:00Z",
	}, "", "  ")
	check(t, err)
	return raw, append(receipt, '\n')
}

func TestResearchHandoffExample(t *testing.T) {
	raw, receipt := handoffFixture(t)
	for name, want := range map[string][]byte{"manifest.json": raw, "receipt.json": receipt} {
		got, err := os.ReadFile(filepath.Join("..", "..", "examples", "research-handoff", name))
		check(t, err)
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from the verified synthetic package", name)
		}
	}
}
