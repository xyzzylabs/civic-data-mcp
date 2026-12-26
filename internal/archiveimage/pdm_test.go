package archiveimage

import (
	"encoding/json"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
)

func pdmSample(t *testing.T) []byte {
	t.Helper()
	ext := map[string]any{}
	field := func(key, source, value string) { ext[key] = map[string]any{"source": source, "value": value} }
	for k, v := range map[string]string{
		"Artist":           `<bdi><a href="https://www.wikidata.org/wiki/Q123" class="extiw" title="d:Q123"><span title="Spanish photographer">A Photographer</span></a></bdi>`,
		"Credit":           `<a rel="nofollow" class="external free" href="https://archive.example.org/exhibit">https://archive.example.org/exhibit</a>`,
		"DateTimeOriginal": "1907", "ImageDescription": "Harbor in 1907", "LicenseShortName": "Public domain", "UsageTerms": "Public domain",
		"AttributionRequired": "false", "Copyrighted": "False", "Restrictions": "",
	} {
		field(k, "commons-desc-page", v)
	}
	field("License", "commons-templates", "pd")
	names := []string{"Harbor", "CC-PD-Mark", "PD-old-80-expired"}
	field("Categories", "commons-categories", strings.Join(names, "|"))
	var cats []any
	for _, c := range names {
		cats = append(cats, map[string]any{"ns": 14, "title": "Category:" + c})
	}
	text := `=={{int:filedesc}}==
{{Information
|description={{en|1=Harbor in 1907}}
|date=1907
|source=https://archive.example.org/exhibit
|author={{Creator:A Photographer}}

|permission=
|other versions=
}}

=={{int:license-header}}==
{{PD-old-auto-expired|deathyear=1934}}

[[Category:Harbor]]`
	slot := map[string]any{"contentmodel": "wikitext", "contentformat": "text/x-wiki", "content": text}
	rev := map[string]any{"revid": 20, "parentid": 17, "slots": map[string]any{"main": slot}}
	im := map[string]any{"url": "https://upload.wikimedia.org/wikipedia/commons/a/a0/Port.jpg", "descriptionurl": commons + "/wiki/File:Port.jpg", "descriptionshorturl": commons + "/wiki/Special:Redirect/page/3", "timestamp": "2020-04-04T10:00:00Z", "mime": "image/jpeg", "sha1": strings.Repeat("a", 40), "size": 4096, "width": 200, "height": 120, "extmetadata": ext}
	page := map[string]any{"title": "File:Port.jpg", "pageid": 3, "ns": 6, "imagerepository": "local", "revisions": []any{rev}, "categories": cats, "imageinfo": []any{im}}
	raw, err := json.Marshal(map[string]any{"batchcomplete": true, "query": map[string]any{"pages": []any{page}}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func pdmFixture(t *testing.T, b []byte) (map[string]string, Record) {
	t.Helper()
	var x pdmResponse
	if err := json.Unmarshal(b, &x); err != nil {
		t.Fatal(err)
	}
	p := x.Query.Pages[0]
	i := p.ImageInfo[0]
	f, ok := pdmMetadata(i.ExtMetadata)
	if !ok {
		t.Fatal("missing or unexpected extmetadata")
	}
	r := Record{Identifier: p.Title, Title: strings.TrimPrefix(p.Title, "File:"), RecordURL: commons + "/wiki/" + url.PathEscape(strings.ReplaceAll(p.Title, " ", "_")), Description: plain(f["ImageDescription"]), Author: plain(f["Artist"]), Attribution: plain(f["Credit"]), DateStatement: f["DateTimeOriginal"], Width: i.Width, Height: i.Height, Uploaded: i.Timestamp, PublisherSHA1: i.SHA1, Bytes: i.Size, Original: commonsOriginal(p.Title, i.URL), Rights: []string{"Public domain"}}
	return f, r
}

func TestPDMFileEvidence(t *testing.T) {
	raw := pdmSample(t)
	f, r := pdmFixture(t, raw)
	if !pdmSummary(f, r) {
		t.Fatal("expected detail lead")
	}
	claims, ok := pdmEvidence(raw, r)
	if !ok || !slices.Contains(claims, "{{PD-old-auto-expired|deathyear=1934}}") || !slices.Contains(claims, pdmMark) || !slices.Contains(claims, commons+"/w/index.php?title=File%3APort.jpg&oldid=20") {
		t.Fatal(claims)
	}
	older := strings.NewReplacer("PD-old-80-expired", "PD-old-100-expired", "deathyear=1934", "deathyear=1917").Replace(string(raw))
	if _, ok = pdmEvidence([]byte(older), r); !ok {
		t.Fatal("older matching explicit declaration")
	}
	for _, pair := range [][2]string{
		{`"batchcomplete":true`, `"batchcomplete":false`},
		{`"batchcomplete":true`, `"batchcomplete":true,"continue":{}`},
		{`"revid":20`, `"revid":20,"revid":21`},
		{`"revid":20`, `"revid":12`},
		{`"revid":20`, `"revid":20,"texthidden":true`},
		{"CC-PD-Mark", "CC-BY"}, {"PD-old-80-expired", "PD-old-80"}, {"PD-old-80-expired", "PD-old-70-expired"},
		{"PD-old-80-expired", "PD-old-100-expired"}, {"PD-old-auto-expired", "PD-old-auto"}, {"PD-old-auto-expired", "PD-old-80-expired"},
		{"Category:Harbor", "Category:Public domain"}, {"Harbor", "Derivative works"},
		{"{{Creator:A Photographer}}", "{{Creator:B Photographer}}"}, {"title=\\\"d:Q123", "title=\\\"d:Q124"},
		{"|permission=", "|permission=NC"}, {"|other versions=", "|other versions=retouched"},
		{"|source=https://archive.example.org/exhibit", "|source=https://archive.example.org/other"},
		{"deathyear=1934", "deathyear=1999"}, {"deathyear=1934", "deathyear=1900"}, {"deathyear=1934", "deathyear=1934|country=US"},
		{"{{PD-old-auto-expired", "{{CC-BY}}{{PD-old-auto-expired"}, {"{{PD-old-auto-expired", "<!--{{PD-old-auto-expired"},
		{"{{PD-old-auto-expired", "{{PD-scan|{{PD-old-auto-expired"}, {"[[Category:Harbor]]", "[[Category:Harbor]] {{No permission}}"},
		{"[[Category:Harbor]]", "[[Category:Harbor]] [[Category:CC-PD-Mark]]"},
		{"commons-templates", "commons-categories"}, {"image/jpeg", "image/png"}, {`"width":200`, `"width":201`},
	} {
		mutated := strings.ReplaceAll(string(raw), pair[0], pair[1])
		if mutated == string(raw) {
			t.Fatal("inert mutation", pair)
		}
		if got, ok := pdmEvidence([]byte(mutated), r); ok || got != nil {
			t.Fatal("unsupported declaration", pair)
		}
	}
}

func TestPDMSummaryIsConservative(t *testing.T) {
	f, r := pdmFixture(t, pdmSample(t))
	for k, v := range map[string]string{
		"License": "cc0", "Restrictions": "no use", "UsageTerms": "No distribution", "Copyrighted": "True", "AttributionRequired": "true", "Permission": "Private", "Credit": "https://example.org", "Artist": "A Photographer", "Categories": "CC-PD-Mark|PD-old-80-expired|Disputed copyright", "LicenseUrl": pdmMark, "OtherTerms": "excluded",
	} {
		old, has := f[k]
		f[k] = v
		if pdmSummary(f, r) {
			t.Fatal(k)
		}
		if has {
			f[k] = old
		} else {
			delete(f, k)
		}
	}
	if !pdmSummary(f, r) {
		t.Fatal("restored fields")
	}
	for _, pair := range [][2]string{{"1907", "1999"}, {"1907", "1907-02-29"}, {"A Photographer", "Unknown Artist"}, {"Harbor", "Copyright violations"}, {"Harbor", "Fair use"}} {
		raw := strings.ReplaceAll(string(pdmSample(t)), pair[0], pair[1])
		x, y := pdmFixture(t, []byte(raw))
		if pdmSummary(x, y) {
			t.Fatal("accepted changed fields", pair)
		}
	}
}

func TestPDMExactCommonsResponse(t *testing.T) {
	path := os.Getenv("CIVIC_PDM_RESPONSE")
	if path == "" {
		t.Skip("set CIVIC_PDM_RESPONSE to a verified Commons category and revision response")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, r := pdmFixture(t, b)
	if !pdmSummary(f, r) {
		t.Fatal("real response failed narrow summary check")
	}
	res, err := parsePage(Search{Archive: "commons", Identifier: r.Identifier, RightsDetail: true}, b, "", "")
	if err != nil || len(res.Rows) != 1 || !res.Rows[0].Eligible || res.Rows[0].License != "PDM-1.0" {
		t.Fatal("failed to verify the real Commons revision via the adapter", err)
	}
	if claims, ok := pdmEvidence(b, r); !ok || !slices.Contains(claims, pdmMark) {
		t.Fatal("real response incomplete")
	}
}

func TestPDMRequiresRevisionCheck(t *testing.T) {
	b := pdmSample(t)
	q := Search{Archive: "commons", Identifier: "File:Port.jpg"}
	page, err := parsePage(q, b, "", "")
	if err != nil || len(page.Rows) != 1 || page.Rows[0].Eligible || !page.Rows[0].PDMReview {
		t.Fatal("summary alone must never pass", err)
	}
	q.RightsDetail = true
	detail, err := parsePage(q, b, "", "")
	if err != nil || len(detail.Rows) != 1 || !detail.Rows[0].Eligible || detail.Rows[0].License != "PDM-1.0" || detail.Rows[0].PDMReview {
		t.Fatal(err, detail.Rows)
	}
	if len(Conflicts([]Page{page, detail})) != 0 {
		t.Fatal("corroborating exact revision rejected")
	}
	denied, err := parsePage(q, []byte(strings.ReplaceAll(string(b), "|permission=", "|permission=forbidden")), "", "")
	if err != nil || len(denied.Rows) != 1 || denied.Rows[0].Eligible || denied.Rows[0].PDMReview || len(Conflicts([]Page{detail, denied})) != 1 {
		t.Fatal("a conflicting detail must require review", err)
	}

	var x pdmResponse
	if err = json.Unmarshal(b, &x); err != nil {
		t.Fatal(err)
	}
	fields := x.Query.Pages[0].ImageInfo[0].ExtMetadata
	for k, v := range map[string]string{"License": "PDM-1.0", "LicenseShortName": "PDM-1.0", "LicenseUrl": pdmMark, "UsageTerms": "", "Copyrighted": "True"} {
		encoded, _ := json.Marshal(v)
		fields[k] = pdmField{Source: "commons-desc-page", Value: encoded}
	}
	malformed, _ := json.Marshal(x)
	bad, err := parsePage(q, malformed, "", "")
	if err != nil || len(bad.Rows) != 1 || bad.Rows[0].Eligible {
		t.Fatal("a raw mark URL cannot bypass revision checks", err)
	}
}
