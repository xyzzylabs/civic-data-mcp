package archiveimage

import (
	"bytes"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/archives"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestDiscoveryAndBoundaries(t *testing.T) {
	root := t.TempDir()
	req := Search{Archive: "icgc", Query: "Exposició", Place: "Barcelona", From: "1888", Until: "1888", Collection: "vistes", Limit: 5, Page: 1, DryRun: true}
	p, err := search(t.Context(), root, req)
	if err != nil || !p.DryRun || !strings.Contains(p.MetadataURL, "/collection/vistes/searchterm/Exposici%C3%B3!Barcelona!1888/field/all!coveraa!datea/") {
		t.Fatal(err, p)
	}
	for _, arg := range []string{
		`{"archive":"commons","query":"https://example.org"}`,
		`{"archive":"icgc","identifier":"x:12/manifest.json"}`,
		`{"archive":"icgc","query":"Barcelona","collection":"../"}`,
		`{"archive":"icgc","query":"Barcelona","from":"1938"}`,
		`{"archive":"commons","query":"Barcelona","until":"1938","from":"1938"}`,
		`{"archive":"icgc","query":"Barcelona","limit":21}`,
		`{"archive":"mdc","query":"Barcelona","from":"1938","until":"1938"}`,
		`{"archive":"commons","identifier":"File:abc.jpg|File:b.jpg"}`,
		`{"archive":"commons","identifier":"File:abc.jpg","page":1}`,
	} {
		arg = strings.TrimSuffix(arg, "}") + `,"dry_run":true}`
		if _, err := Online()[0].Run(root, []byte(arg)); err == nil {
			t.Fatal(arg)
		}
	}
	if _, err := Online()[1].Run(root, []byte(`{"archive":"commons","identifier":"File:Sample.jpg","url":"https://example.org/file","dry_run":true}`)); err == nil {
		t.Fatal("arbitrary URL")
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
	req.DryRun = false
	raw := []byte(`{"totalResults":10,"items":[{"collectionAlias":"vistes","itemId":"42","title":"Exposició","metadataFields":[{"field":"date","value":"1888"},{"field":"coveraa","value":"Barcelona"}]}]}`)
	saved, err := save(t.Context(), root, entry{Schema: version, Search: &req, Data: raw, Access: today()})
	if err != nil || saved.Next != 2 || len(saved.Rows) != 1 || saved.Rows[0].Eligible || saved.Rows[0].Identifier != "vistes:42" || saved.Rows[0].WorkDate != "1888" {
		t.Fatal(saved, err)
	}
	if _, err := capture(t.Context(), root, Capture{Archive: "icgc", Identifier: "vistes:42", Metadata: saved.ID, DryRun: true}); err == nil {
		t.Fatal("search result authorized media")
	}
	req.Collection = "catalunya"
	if _, err := parsePage(req, raw, saved.ID, today()); err == nil {
		t.Fatal("cross collection")
	}
}

func TestRightsAndServiceBinding(t *testing.T) {
	for _, s := range []string{"", "https://creativecommons.org.evil/licenses/by/4.0/", "https://creativecommons.org/licenses/by-nc/4.0/", "http://creativecommons.org/licenses/by-nd/4.0/", "https://creativecommons.org/licenses/by/4.0/?bad", "http://example.org"} {
		if license(s) != "" {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"https://creativecommons.org/licenses/by-sa/3.0/", "http://creativecommons.org/licenses/by/4.0/deed.ca", "https://creativecommons.org/publicdomain/mark/1.0/", "http://creativecommons.org/publicdomain/zero/1.0/deed.en"} {
		if license(s) == "" {
			t.Fatal(s)
		}
	}
	valid := `{"label":"City","metadata":[{"label":"Autor","value":"Author"},{"label":"Any original","value":"1929"},{"label":"Drets","value":"https://creativecommons.org/licenses/by/4.0/"}],"sequences":[{"canvases":[{"images":[{"resource":{"@id":"https://cdm21058.contentdm.oclc.org/iiif/2/map:2/full/full/0/default.jpg","service":{"@id":"https://cdm21058.contentdm.oclc.org/iiif/2/map:2"},"width":200,"height":120,"format":"image/jpeg"}}]}]}]}`
	for _, c := range []struct {
		raw string
		ok  bool
	}{
		{valid, true},
		{strings.Replace(valid, `"metadata":[`, `"attribution":["All rights reserved"],"metadata":[`, 1), false},
		{strings.Replace(valid, `"metadata":[`, `"metadata":[{"label":"RightsStatement","value":"No redistribution"},`, 1), false},
		{strings.Replace(valid, `"resource":{`, `"resource":{"license":"https://creativecommons.org/licenses/by-nc/4.0/",`, 1), false},
		{strings.Replace(valid, `"images":[`, `"rights":"All rights reserved","images":[`, 1), false},
		{strings.Replace(valid, `"metadata":[`, `"metadata":[{"label":"Rights","value":"All rights reserved"},`, 1), false},
		{strings.Replace(valid, `"metadata":[`, `"metadata":[{"label":"Copyright","value":"Restricted"},`, 1), false},
		{strings.Replace(valid, `"resource":{`, `"resource":{"license":"https://creativecommons.org/licenses/by/4.0/",`, 1), true},
		{strings.ReplaceAll(valid, "map:2", "map:1"), false},
		{strings.ReplaceAll(valid, "cdm21058", "cdm21055"), false},
		{strings.ReplaceAll(valid, "by/", "by-nc/"), false},
		{strings.ReplaceAll(valid, "Drets", "Unknown"), false},
		{strings.Replace(valid, `"metadata":`, `"license":"https://creativecommons.org/publicdomain/zero/1.0/","metadata":`, 1), false},
	} {
		r, err := iiif("mdc", "map:2", "https://mdc.csuc.cat/digital/collection/map/id/2", []byte(c.raw))
		if err != nil || r.Eligible != c.ok || r.WorkDate != "1929" {
			t.Fatal(c, err, r)
		}
	}
	for _, bad := range []string{"http://upload.wikimedia.org/wikipedia/commons/a/a0/Name.jpg", "https://upload.wikimedia.org.bad/wikipedia/commons/a/a0/Name.jpg", "https://user@upload.wikimedia.org/wikipedia/commons/a/a0/Name.jpg", "https://upload.wikimedia.org/wikipedia/commons/a/a0/Other.jpg", "https://upload.wikimedia.org/wikipedia/commons/a/a0/..%2fName.jpg"} {
		if commonsOriginal("File:Name.jpg", bad) != "" {
			t.Fatal(bad)
		}
	}
}

func jpegBytes(t *testing.T) []byte {
	var out bytes.Buffer
	if err := jpeg.Encode(&out, image.NewGray(image.Rect(0, 0, 20, 10)), nil); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
func commonsMetadata(image []byte) []byte {
	return []byte(fmt.Sprintf(`{"batchcomplete":true,"query":{"pages":[{"ns":6,"title":"File:City harbor.jpg","imageinfo":[{"mime":"image/jpeg","width":20,"height":10,"size":%d,"sha1":"%x","timestamp":"2020-02-29T00:00:00Z","url":"https://upload.wikimedia.org/wikipedia/commons/a/ab/City_harbor.jpg?utm_source=tracking","extmetadata":{"Artist":{"value":"<b>Author</b>"},"CommonsMetadataExtension":{"value":1.2},"ImageDescription":{"value":"Port of Barcelona in 1938"},"DateTimeOriginal":{"value":"2019-09-10 00:01"},"LicenseShortName":{"value":"CC BY 4.0"},"LicenseUrl":{"value":"https://creativecommons.org/licenses/by/4.0/"},"License":{"value":"cc-by-4.0"},"Restrictions":{"value":""}}}]}]}}`, len(image), sha1.Sum(image)))
}

func TestCommonsMetadataRights(t *testing.T) {
	q := Search{Archive: "commons", Identifier: "File:City harbor.jpg"}
	raw := string(commonsMetadata(jpegBytes(t)))
	for _, c := range []struct {
		from, to string
		ok       bool
	}{
		{"unused", "", true},
		{"cc-by-4.0", "pd", false},
		{"<b>Author</b>", "", false},
		{`"LicenseShortName"`, `"UsageTerms":{"value":"All rights reserved"},"LicenseShortName"`, false},
		{"CC BY 4.0", "CC BY-ND 4.0", false},
		{`"Restrictions":{"value":""}`, `"Restrictions":{"value":"limited"}`, false},
		{`"Restrictions":{"value":""}`, `"Restrictions":{"value":false}`, false},
		{`"LicenseShortName"`, `"Permission":{"value":"No reuse"},"LicenseShortName"`, false},
		{`"LicenseShortName"`, `"Permission":{"value":"https://creativecommons.org/licenses/by/4.0/"},"LicenseShortName"`, true},
		{`"LicenseShortName"`, `"Permission":{"value":"https://creativecommons.org/licenses/by-sa/3.0/"},"LicenseShortName"`, false},
		{`"LicenseShortName"`, `"AttributionRequired":{"value":"false"},"LicenseShortName"`, false},
		{`"LicenseShortName"`, `"Copyrighted":{"value":"False"},"LicenseShortName"`, false},
		{`"LicenseShortName"`, `"RightsStatement":{"value":"No reuse"},"LicenseShortName"`, false},
		{`"LicenseShortName"`, `"UsageTerms":{"value":true},"LicenseShortName"`, false},
		{`"LicenseShortName"`, `"Restrictions2":{"value":"restricted"},"LicenseShortName"`, false},
		{"upload.wikimedia.org", "other.example", false},
	} {
		p, err := parsePage(q, []byte(strings.ReplaceAll(raw, c.from, c.to)), "", today())
		if err != nil || len(p.Rows) != 1 || p.Rows[0].Eligible != c.ok || (c.ok && p.Rows[0].Author != "Author") || p.Rows[0].WorkDate != "" || strings.Contains(p.Rows[0].Original, "?") {
			t.Fatal(err, c, p)
		}
	}
}

func TestImportReplayAndTamper(t *testing.T) {
	root := t.TempDir()
	b := jpegBytes(t)
	q := Search{Archive: "commons", Identifier: "File:City harbor.jpg"}
	m, err := save(t.Context(), root, entry{Schema: version, Search: &q, Data: commonsMetadata(b), Access: today()})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "input.jpg")
	if err = os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"archive": "commons", "identifier": q.Identifier, "metadata_capture_id": m.ID, "sha256": snapshot.Hash(b), "access_date": today()}
	run := func() (Page, error) {
		raw, _ := json.Marshal(args)
		return Import(t.Context(), root, path, bytes.NewReader(raw))
	}
	p, err := run()
	if err != nil || p.Image == nil || p.Image.Width != 20 || p.Image.SHA != snapshot.Hash(b) || p.Metadata != m.ID || p.Image.Source != "operator_pinned_import" {
		t.Fatal(p, err)
	}
	checked, err := Offline()[0].Run(root, []byte(fmt.Sprintf(`{"capture_id":"%s"}`, p.ID)))
	if err != nil || !reflect.DeepEqual(p, checked) {
		t.Fatal(err, checked)
	}
	args["sha256"] = snapshot.Hash(nil)
	if _, err := run(); err == nil {
		t.Fatal("missed image pin mismatch")
	}
	args["sha256"] = snapshot.Hash(b)
	args["url"] = "https://example.org"
	if _, err := run(); err == nil {
		t.Fatal("accepted arbitrary URL")
	}
	installed := filepath.Join(root, p.Image.Path)
	if err := os.Chmod(installed, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(installed, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := read(t.Context(), root, p.ID); err == nil {
		t.Fatal("missed file corruption")
	}
	n := 0
	err = VisitDescriptions(t.Context(), root, func(a archives.Archive, c archives.Receipt, i archives.Item) error {
		n++
		if a.ID != "commons" || c.CaptureID != m.ID || len(i.Dates) != 0 || !strings.Contains(i.Subjects[0], "1938") {
			t.Fatal(a, c, i)
		}
		return nil
	})
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	metadata := filepath.Join(root, folder, m.ID+".json")
	if err := os.Chmod(metadata, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(metadata, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := read(t.Context(), root, m.ID); err == nil {
		t.Fatal("missed metadata corruption")
	}
}

func TestBoundedDimensions(t *testing.T) {
	if _, _, err := dimensions(Capture{}, Record{Width: 9000, Height: 9000}); err == nil {
		t.Fatal("oversized original")
	}
	if w, h, err := dimensions(Capture{Width: 512}, Record{Width: 2957, Height: 3912}); err != nil || w != 512 || h != 677 {
		t.Fatal(w, h, err)
	}
	for _, c := range []Capture{{Archive: "icgc", Identifier: "map:2", Width: 5000}, {Archive: "commons", Identifier: "File:Map.jpg", Width: 512}} {
		if err := c.validate(); err == nil {
			t.Fatal(c)
		}
	}
}

func TestSavedImages(t *testing.T) {
	root := os.Getenv("CIVIC_ARCHIVE_IMAGE_STORE")
	if root == "" {
		t.Skip("requires private archive-image metadata and JPEG captures")
	}
	seen := map[string]bool{}
	for _, dir := range []string{folder, "archive-pages"} {
		paths, err := filepath.Glob(filepath.Join(root, dir, "*.json"))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			id := strings.TrimSuffix(filepath.Base(path), ".json")
			p, err := read(t.Context(), root, id)
			if err != nil {
				t.Fatal(err)
			}
			if len(p.Rows) == 0 {
				continue
			}
			if p.Image != nil {
				if !p.Rows[0].Eligible || p.Image.Bytes < 1 || p.Image.Width < 1 {
					t.Fatal(id)
				}
				seen["image-"+p.Archive] = true
			}
			if p.Archive == "mdc" && !p.Rows[0].Eligible {
				seen["restricted"] = true
			}
			if p.Archive == "icgc" && len(p.Rows) > 1 {
				seen["icgc-search"] = true
			}
		}
	}
	if err := VisitDescriptions(t.Context(), root, func(a archives.Archive, r archives.Receipt, i archives.Item) error {
		if len(i.Dates) > 0 {
			t.Fatal("unexpected work date from upload")
		}
		if len(i.Subjects) > 0 && strings.Contains(i.Subjects[0], "17 March 1938") {
			seen["commons-caption"] = true
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"image-icgc", "image-commons", "restricted", "icgc-search", "commons-caption"} {
		if !seen[k] {
			t.Error(k)
		}
	}
}

func TestMDCDiscovery(t *testing.T) {
	q := Search{Archive: "mdc", Query: "Exposicio", Place: "Barcelona", Collection: "afceccf", Limit: 5, Page: 1}
	raw := []byte(`{"totalResults":17,"items":[{"collectionAlias":"afceccf","itemId":"42","title":"Exposició","metadataFields":[{"field":"descri","value":"Barcelona"}]}]}`)
	store := t.TempDir()
	p, err := save(t.Context(), store, entry{Schema: version, Search: &q, Data: raw, Access: today()})
	if err != nil || len(p.Rows) != 1 || p.MetadataURL != "https://mdc.csuc.cat/digital/api/search/collection/afceccf/searchterm/Exposicio%20Barcelona/field/all/mode/all/conn/and/maxRecords/5/page/1" {
		t.Fatal(p, err)
	}
	r := p.Rows[0]
	if r.RecordURL != "https://mdc.csuc.cat/digital/collection/afceccf/id/42" || r.Eligible || r.Description != "Barcelona" {
		t.Fatal(r)
	}
	if _, err = capture(t.Context(), store, Capture{Archive: "mdc", Identifier: r.Identifier, Metadata: p.ID, DryRun: true}); err == nil {
		t.Fatal("MDC search authorized a file")
	}
	exact := Page{Archive: "mdc", Rows: []Record{{Identifier: r.Identifier, Eligible: true, License: "CC0-1.0"}}}
	if len(Conflicts([]Page{p, exact})) != 0 {
		t.Fatal("catalog summary treated as a conflicting rights statement")
	}
	q.Collection = "other"
	if _, err = parsePage(q, raw, p.ID, today()); err == nil {
		t.Fatal("cross-collection MDC record")
	}
}
