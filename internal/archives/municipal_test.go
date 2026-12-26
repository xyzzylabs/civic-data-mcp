package archives

import (
	"strings"
	"testing"
)

func municipalHTML(path, title, body string) string {
	link := municipalOrigin + path
	return `<!doctype html><html lang="ca"><head><link rel="canonical" href="` + link + `">
 <meta property="og:url" content="` + link + `">
 <meta property="og:site_name" content="Arxiu Municipal de Barcelona">
 <meta property="og:title" content="` + title + `">
 <meta property="og:updated_time" content="2025-03-18T17:22:55+01:00"></head><body>` + body + `</body></html>`
}
func TestMunicipalExhibition(t *testing.T) {
	a, _ := lookup("amb")
	q := Request{Archive: "amb", Action: "records"}
	root := t.TempDir()
	body := municipalHTML(municipalIndex, "Exposicions Virtuals", `<strong class="strongTitle"><a href="`+municipalPath(municipalFeatured)+`">Setmana Tràgica</a></strong><strong class="strongTitle"><a href="https://elsewhere.invalid/data">External link</a></strong>`)
	p, err := fixture(t, root, q, a.Endpoint, body)
	if err != nil || p.Items != 1 || p.Preview[0].ID != municipalFeatured || p.Preview[0].Updated != "" {
		t.Fatal(p, err)
	}
	q.Action = "record"
	q.Identifier = municipalFeatured
	path := municipalPath(q.Identifier)
	p, err = fixture(t, root, q, municipalOrigin+path, municipalHTML(path, "Setmana Tràgica", ""))
	if err != nil || p.Items != 1 || p.Preview[0].Updated != "2025-03-18T16:22:55Z" || len(p.Preview[0].Dates) != 0 {
		t.Fatal(p, err)
	}
	got, err := search(t.Context(), root, Search{Archive: "amb", Query: "setmana tragica"})
	if err != nil || got.Total != 2 || got.Distinct != 1 {
		t.Fatal(got, err)
	}
	_, err = fixture(t, root, q, municipalOrigin+path, body)
	checkCode(t, err, "invalid_archive")
	for _, id := range []string{"", "..", "/../../admin", "a%2fb", "http://example.org", "test?img=1", "name:unknown", "example.jpg", municipalGroup} {
		q.Identifier = id
		if _, err := municipalAddress(a, q, ""); err == nil {
			t.Errorf("accepted %q", id)
		}
	}
	for _, bad := range []Request{{Archive: "amb", Action: "records", Set: "unknown"}, {Archive: "amb", Action: "sets", From: "2025-01-01"}, {Archive: "amb", Action: "records", Identifier: "data"}, {Archive: "amb", Action: "next"}} {
		if _, err := municipalAddress(a, bad, ""); err == nil {
			t.Error(bad)
		}
	}
}

func TestMunicipalCaptions(t *testing.T) {
	q := Request{Archive: "amb", Action: "records", Set: "setmana-tragica:el-fets-de-juliol-la-ciutat-en-flames-0"}
	path := municipalPath(q.Set)
	slide := `<div class="item"><h2 class="titleSection"><span>Port </span>de Barcelona 1909</h2><div class="textCarousel">Unindexed body</div><a class="galery-main-class" href="/arxiumunicipal/sites/default/files/2025-03/01_01.jpg"><img src="https://example.org/image.jpg"></a></div>`
	page := func(content string) string {
		return municipalHTML(path, "Exhibition", `<div class="multimedia-carousel owl-carousel">`+content+`</div>`)
	}
	root := t.TempDir()
	p, err := fixture(t, root, q, municipalOrigin+path, page(slide))
	if err != nil || p.Items != 1 {
		t.Fatal(p, err)
	}
	row := p.Preview[0]
	if row.Titles[0] != "Port de Barcelona 1909" || len(row.Rights) > 0 || len(row.Dates) > 0 || row.Link != municipalOrigin+path || !strings.HasPrefix(row.ID, q.Set+":caption:") {
		t.Fatal(row)
	}
	single := Request{Archive: "amb", Action: "record", Identifier: row.ID}
	another := strings.Replace(slide, "01_01.jpg", "02_02.jpg", 1)
	item, err := fixture(t, root, single, municipalOrigin+path, page(another+slide))
	if err != nil || item.Items != 1 || item.Preview[0].ID != row.ID || item.Preview[0].Updated != "" {
		t.Fatal(item, err)
	}
	_, err = fixture(t, root, single, municipalOrigin+path, page(another))
	checkCode(t, err, "not_found")
	a, _ := lookup("amb")
	for _, id := range []string{"setmana-tragica:caption:" + strings.Repeat("a", 64), q.Set + ":caption:bad", row.ID + "?extra", q.Set + ":caption:" + strings.Repeat("z", 64)} {
		single.Identifier = id
		if _, err := municipalAddress(a, single, ""); err == nil {
			t.Errorf("accepted %q", id)
		}
	}
	for _, bad := range []string{"", slide + slide, strings.Replace(slide, "/arxiumunicipal/", "https://other.invalid/", 1), strings.Replace(slide, "titleSection", "other", 1)} {
		_, err = fixture(t, root, q, municipalOrigin+path, page(bad))
		checkCode(t, err, "invalid_archive")
	}
}
