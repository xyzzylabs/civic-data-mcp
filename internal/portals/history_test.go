package portals

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type historyFixture struct {
	root, id string
	base     Result
}

func newHistoryFixture(t *testing.T, ckan bool) historyFixture {
	t.Helper()
	root := t.TempDir()
	s, q := expandedSocrata()
	q.Columns, q.Limit = []string{"unused", "dia"}, 2
	raw := []byte(`[{"dia":"2025-01-01"},{"dia":"2025-01-01"},{"dia":"2025-01-02"}]`)
	if ckan {
		q = Request{Portal: "barcelona", DatasetID: ckanPID, ResourceID: ckanRID, Limit: 1, Columns: []string{"lat", "lon", "day"}}
		catalog := ckanSites[q.Portal] + "/api/3/action/package_search?rows=1000&sort=name%20asc"
		other := strings.Replace(ckanDS, ckanRID, ckanOther, 1)
		s = Seed{Portal: q.Portal, DatasetID: q.DatasetID, Route: "ckan_datastore", Options: []Request{q},
			Metadata: ckanSuccess(ckanFixture(ckanDS + "," + other)), MetadataSource: expandedReceipt(catalog, []byte("bulk"))}
		raw = historyCKANBody(ckanRID, 0, 3, 1)
	}
	out, body, err := expanded(t.Context(), s, q, func(_ context.Context, u string) (payload, error) {
		return payload{expandedReceipt(u, raw), raw}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	id, err := SaveSample(t.Context(), root, s, out, body)
	if err != nil {
		t.Fatal(err)
	}
	base, err := HistoryBase(t.Context(), root, id)
	if err != nil || !base.More {
		t.Fatal("expected a verified prefix", err)
	}
	return historyFixture{root, id, base}
}

func historyCKANBody(resource string, offset, total, id int) []byte {
	return ckanSuccess(fmt.Sprintf(`{"resource_id":%q,"limit":1,"offset":%d,"total":%d,"fields":[{"id":"_id","type":"int"},{"id":"lat"},{"id":"lon"},{"id":"day"}],"records":[{"_id":%d,"lat":"41.5","lon":"2.2","day":"2025-01-01"}]}`, resource, offset, total, id))
}

func (f historyFixture) page(t *testing.T, h HistoryQuery, b []byte) HistoryPage {
	t.Helper()
	u, err := historyURL(f.base, h)
	if err != nil {
		t.Fatal(err)
	}
	// Always hit an exact synthetic cache entry. No publisher request.
	p := payload{expandedReceipt(u, b), b}
	e := Engine{cache: map[string]cacheItem{u: {p: p, at: time.Now()}}}
	got, err := e.CaptureHistory(t.Context(), f.root, f.base, h)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (f historyFixture) pages(t *testing.T) []HistoryPage {
	t.Helper()
	return []HistoryPage{
		f.page(t, HistoryQuery{Order: "count", Limit: 1}, []byte(`[{"civic_count":"3"}]`)),
		f.page(t, HistoryQuery{Order: "source", Limit: 2}, []byte(`[
	{"dia":"2025-01-01","civic_row_id":"one"},
	{"dia":"2025-01-01","civic_row_id":"two"}
]
`)),
		f.page(t, HistoryQuery{Order: "late", Limit: 2}, []byte(`[{"dia":"2025-01-02","civic_row_id":"three"},{"civic_row_id":"one","dia":"2025-01-01"}]`)),
	}
}

func TestHistoryStoreAndReplay(t *testing.T) {
	f := newHistoryFixture(t, false)
	pages := f.pages(t)
	h, err := InstallHistory(t.Context(), f.root, f.id, pages)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := json.Marshal(h.Manifest)
	if err != nil || snapshot.Hash(receipt) != h.ID {
		t.Fatal("history ID must bind the ordered manifest", err)
	}
	// Distinct IDs can project to identical values. Repeats share the index
	// first assigned in receipt order, including across alternative orders.
	if h.PrimaryTotal != 3 || h.PrimaryRows != 3 || h.Sampled != 4 || h.Resources != 1 ||
		len(h.Combined.Rows) != 3 || h.Combined.More || h.Combined.Total == nil || *h.Combined.Total != 3 || h.Combined.NextOffset != nil ||
		!slices.Equal(h.Added, []int{0, 2, 1}) || !reflect.DeepEqual(h.Indices, [][]int{nil, {0, 1}, {2, 0}}) ||
		!reflect.DeepEqual(h.Combined.Rows[0], h.Combined.Rows[1]) || h.Combined.Rows[2]["dia"] != "2025-01-02" {
		t.Fatalf("unexpected deduplication: %v %v %v", h.Indices, h.Added, h.Combined.Rows)
	}
	if len(h.Combined.Sources) != 1+len(pages) || !reflect.DeepEqual(h.Combined.Sources[0], f.base.Sources[0]) {
		t.Fatal("expected the original catalogue and one source per history page")
	}
	for i, page := range pages {
		if !reflect.DeepEqual(h.Combined.Sources[i+1], page.Source) {
			t.Fatal("changed source order", i)
		}
		body, err := historyBytes(f.root, historyBodies, page.Source.SHA256, maxResponse)
		if err != nil || len(body) != page.Source.Bytes || i == 1 && !bytes.HasSuffix(body, []byte("]\n")) {
			t.Fatal("raw page not preserved", err)
		}
	}
	for _, row := range h.Combined.Rows {
		if len(row) != 1 || row["dia"] == nil {
			t.Fatal("native ID escaped projection", row)
		}
	}
	for folder, id := range map[string]string{historyManifests: h.ID, historyBodies: pages[1].Source.SHA256} {
		file := filepath.Join(f.root, folder, id+".json")
		if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0400 {
			t.Fatal("expected read-only history file", st, err)
		}
	}
	again, err := InstallHistory(t.Context(), f.root, f.id, pages)
	if err != nil || !reflect.DeepEqual(again, h) {
		t.Fatal("non-idempotent installation", err)
	}
	result, replay, err := ReadSampleSet(t.Context(), f.root, h.ID)
	if err != nil || !reflect.DeepEqual(replay, h) || !reflect.DeepEqual(result, h.Combined) {
		t.Fatal("offline history replay changed", err)
	}
	result, replay, err = ReadSampleSet(t.Context(), f.root, f.id)
	if err != nil || replay != nil || !reflect.DeepEqual(result, f.base) {
		t.Fatal("ordinary sample lookup changed", err)
	}
	reordered, err := InstallHistory(t.Context(), f.root, f.id, []HistoryPage{pages[0], pages[2], pages[1]})
	if err != nil || reordered.ID == h.ID || !reflect.DeepEqual(reordered.Indices, [][]int{nil, {0, 1}, {1, 2}}) || reordered.Combined.Rows[0]["dia"] != "2025-01-02" {
		t.Fatal("receipt order must bind the ID and offsets", err)
	}
	partialCount := f.page(t, HistoryQuery{Order: "count", Limit: 1}, []byte(`[{"civic_count":"20"}]`))
	partial, err := InstallHistory(t.Context(), f.root, f.id, []HistoryPage{partialCount, pages[1], pages[2]})
	if err != nil || !partial.Combined.More || partial.Combined.Total == nil || *partial.Combined.Total != 20 || partial.Combined.NextOffset != nil {
		t.Fatal("sampling gaps must be visible without inventing a next offset", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ReadHistory(ctx, f.root, h.ID); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation", err)
	}
}

func TestHistoryResourceScope(t *testing.T) {
	f := newHistoryFixture(t, true)
	if len(f.base.Datasets[0].Resources) != 2 {
		t.Fatal("lost pinned CKAN resource list")
	}
	primary := []HistoryPage{
		f.page(t, HistoryQuery{Order: "source", Limit: 1}, historyCKANBody(ckanRID, 0, 2, 1)),
		f.page(t, HistoryQuery{Order: "source", Limit: 1, Offset: 1}, historyCKANBody(ckanRID, 1, 2, 2)),
	}
	secondary := f.page(t, HistoryQuery{ResourceID: ckanOther, Order: "source", Limit: 1}, historyCKANBody(ckanOther, 0, 1, 1))
	pages := append(slices.Clone(primary), secondary)
	h, err := InstallHistory(t.Context(), f.root, f.id, pages)
	if err != nil {
		t.Fatal(err)
	}
	if h.Resources != 2 || h.PrimaryTotal != 2 || h.PrimaryRows != 2 || h.Sampled != 3 ||
		!h.Combined.More || h.Combined.Total != nil || len(h.Combined.Rows) != 3 || !slices.Equal(h.Added, []int{1, 1, 1}) ||
		!reflect.DeepEqual(h.Indices, [][]int{{0}, {1}, {2}}) || !reflect.DeepEqual(h.Combined.Rows[0], h.Combined.Rows[2]) {
		t.Fatalf("incorrect resource scope: %d resources, %d primary rows, indices %v", h.Resources, h.PrimaryRows, h.Indices)
	}
	if got, err := ReadHistory(t.Context(), f.root, h.ID); err != nil || !reflect.DeepEqual(h, got) {
		t.Fatal("resource scope changed", err)
	}
	for _, id := range []string{ckanRID, ckanPID, "../other"} {
		if _, err := historyURL(f.base, HistoryQuery{Order: "source", Limit: 1, ResourceID: id}); err == nil {
			t.Errorf("accepted unbound resource %q", id)
		}
	}
	wrong := historyCKANBody(ckanRID, 0, 1, 1)
	_, _, err = decodeHistory(t.Context(), f.base, secondary.Query, payload{expandedReceipt(secondary.Source.URL, wrong), wrong})
	requireSampleCode(t, err, "schema_changed")
	mismatch := f.page(t, HistoryQuery{Order: "source", Limit: 1, Offset: 1}, historyCKANBody(ckanRID, 1, 3, 2))
	if _, err := InstallHistory(t.Context(), f.root, f.id, []HistoryPage{primary[0], mismatch}); err == nil {
		t.Fatal("inconsistent primary totals")
	}
	estimatedBody := bytes.Replace(historyCKANBody(ckanOther, 0, 1, 1), []byte(`"total":1`), []byte(`"total":1,"total_was_estimated":true`), 1)
	estimated := f.page(t, HistoryQuery{ResourceID: ckanOther, Order: "early", Limit: 1}, estimatedBody)
	_, err = InstallHistory(t.Context(), f.root, f.id, append(slices.Clone(primary), estimated))
	requireSampleCode(t, err, "inconsistent_history")
	impossible := f.page(t, HistoryQuery{ResourceID: ckanOther, Order: "late", Limit: 1}, historyCKANBody(ckanOther, 0, 1, 2))
	if _, err := InstallHistory(t.Context(), f.root, f.id, append(pages, impossible)); err == nil {
		t.Fatal("secondary resource exceeds its own total")
	}
}

func TestHistoryQueryOrder(t *testing.T) {
	f := newHistoryFixture(t, false)
	get := func(base Result, h HistoryQuery) url.Values {
		t.Helper()
		raw, err := historyURL(base, h)
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return u.Query()
	}
	if p := get(f.base, HistoryQuery{Order: "count", Limit: 1}); len(p) != 1 || p.Get("$select") != "count(*) as civic_count" {
		t.Fatal(p)
	}
	for order, sort := range map[string]string{"source": ":id", "early": "dia asc,:id", "late": "dia desc,:id"} {
		p := get(f.base, HistoryQuery{Order: order, Offset: 45, Limit: 7})
		if p.Get("$order") != sort || p.Get("$limit") != "7" || p.Get("$offset") != "45" || p.Get("$select") != "unused,dia,:id as civic_row_id" ||
			order == "source" && p.Has("$where") || order != "source" && p.Get("$where") != "dia is not null" {
			t.Fatal(order, p)
		}
	}
	base := f.base
	base.Request.DatasetID = "qg74-87s9"
	base.Request.Columns = []string{"latitud", "longitud", "ano", "mes"}
	base.Sources = slices.Clone(base.Sources)
	base.Sources[1].URL = strings.Replace(base.Sources[1].URL, "abcd-1234", base.Request.DatasetID, 1)
	for order, sort := range map[string]string{"late": "ano desc,mes desc,:id", "early": "ano asc,mes asc,:id", "north": "latitud desc,:id", "south": "latitud asc,:id"} {
		if p := get(base, HistoryQuery{Order: order, Limit: 1}); p.Get("$order") != sort {
			t.Fatal(order, p)
		}
	}
	ckan := newHistoryFixture(t, true)
	for order, sort := range map[string]string{"source": "_id asc", "north": "lat desc,_id asc", "south": "lat asc,_id asc", "early": "day asc,_id asc", "late": "day desc,_id asc"} {
		p := get(ckan.base, HistoryQuery{Order: order, Limit: 15, Offset: 2, ResourceID: ckanOther})
		if p.Get("sort") != sort || p.Get("fields") != "_id,lat,lon,day" || p.Get("resource_id") != ckanOther || p.Get("limit") != "15" || p.Get("offset") != "2" {
			t.Fatal(order, p)
		}
	}
}

func TestHistoryQueryGuards(t *testing.T) {
	f := newHistoryFixture(t, false)
	for _, h := range []HistoryQuery{
		{}, {Order: "source", Limit: 501}, {Order: "source", Offset: -1, Limit: 1},
		{Order: "source", Offset: 50000001, Limit: 1}, {Order: "unknown", Limit: 1},
		{Order: "count", Limit: 2}, {Order: "count", Limit: 1, Offset: 1},
		{Order: "source", Limit: 1, ResourceID: ckanOther}, {Order: "north", Limit: 1},
	} {
		if _, err := historyURL(f.base, h); err == nil {
			t.Errorf("accepted %+v", h)
		}
	}
	h := HistoryQuery{Order: "early", Limit: 1}
	for _, columns := range [][]string{
		{"dia"}, {"dia", "dia"}, {"lat", "dia desc"}, {"lat", "a,b"}, {"lat", "a.b"},
		{"lat", "_id"}, {"lat", "_ID"}, {"lat", "civic_row_id"}, {"lat", "CIVIC_ROW_ID"},
	} {
		base := f.base
		base.Request.Columns = columns
		if _, err := historyURL(base, h); err == nil {
			t.Errorf("accepted %q", columns)
		}
	}
	for i, change := range []func(*Result){
		func(p *Result) { p.Request.Offset = 1 },
		func(p *Result) { p.Request.Filters = map[string]string{"dia": "2025-01-01"} },
		func(p *Result) { p.More = false },
		func(p *Result) { p.Sources = nil },
		func(p *Result) { p.Sources[1].URL = "https://example.org/data" },
		func(p *Result) { p.Sources[1].URL = sodaBase + "/resource/efgh-5678.json?" },
	} {
		base := f.base
		base.Sources = slices.Clone(base.Sources)
		change(&base)
		if _, err := historyURL(base, h); err == nil {
			t.Errorf("accepted invalid prefix %d", i)
		}
	}
}

func TestHistoryCIDO(t *testing.T) {
	const endpoint = "https://api.diba.cat/dadesobertes/cido/v1/convenis?filter%5BidAmbit%5D=70&sort=-maxDataPublicacioDocument&page%5Blimit%5D=100&page%5Boffset%5D=0"
	base := Result{Mode: "diba_cido", More: true, Request: Request{Portal: "diba", DatasetID: dibaTestID, Columns: []string{"idAmbit", "day"}}, Sources: []Source{{}, {URL: endpoint}}}
	h := HistoryQuery{Order: "source", Offset: 2, Limit: 1}
	raw, err := historyURL(base, h)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	p := u.Query()
	if p.Get("filter[idAmbit]") != "70" || p.Get("sort") != "-maxDataPublicacioDocument" || p.Get("page[offset]") != "2" || p.Get("page[limit]") != "1" {
		t.Fatal(p)
	}
	b := []byte(`{"meta":{"totalResourceCount":3},"data":[{"id":"100","attributes":{"idAmbit":70,"day":"2025-04-02","other":"omitted"}}]}`)
	meta, rows, err := decodeHistory(t.Context(), base, h, payload{expandedReceipt(raw, b), b})
	if err != nil || meta.Total == nil || *meta.Total != 3 || len(rows) != 1 || rows[0]["_id"] != "100" || len(rows[0]) != 3 {
		t.Fatal(meta, rows, err)
	}
	h.Order = "early"
	if _, err := historyURL(base, h); err == nil {
		t.Fatal("CIDO only supports the distribution order")
	}
}

func TestHistoryRejectsUnusableNativeIDs(t *testing.T) {
	f := newHistoryFixture(t, false)
	for _, body := range []string{
		`[null]`, `[{}]`, `[{"civic_row_id":""}]`, `[{"civic_row_id":"  "}]`,
		`[{"civic_row_id":"x\ny"}]`, `[{"civic_row_id":1.1}]`, `[{"civic_row_id":true}]`,
		`[{"civic_row_id":"` + strings.Repeat("x", 257) + `"}]`,
		`[{"civic_row_id":"a","unrequested":2}]`, `[{"civic_row_id":"a","civic_row_id":"b"}]`,
		`[{"civic_row_id":"a"},{"civic_row_id":"a"}]`,
		`[{"civic_row_id":1},{"civic_row_id":2},{"civic_row_id":3}]`,
	} {
		h := HistoryQuery{Order: "source", Limit: 2}
		u, err := historyURL(f.base, h)
		if err != nil {
			t.Fatal(err)
		}
		b := []byte(body)
		_, _, err = decodeHistory(t.Context(), f.base, h, payload{expandedReceipt(u, b), b})
		requireSampleCode(t, err, "schema_changed")
	}
}

func TestHistoryConflicts(t *testing.T) {
	f := newHistoryFixture(t, false)
	pages := f.pages(t)
	changed := f.page(t, HistoryQuery{Order: "late", Limit: 1}, []byte(`[{"dia":"2025-06-02","civic_row_id":"two"}]`))
	short := f.page(t, HistoryQuery{Order: "source", Offset: 1, Limit: 2}, []byte(`[{"dia":"2025-01-02","civic_row_id":"three"}]`))
	for name, bad := range map[string][]HistoryPage{
		"missing count":   pages[1:],
		"one data page":   pages[:2],
		"short source":    {pages[0], pages[1], short},
		"conflicting row": {pages[0], pages[1], changed},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := InstallHistory(t.Context(), f.root, f.id, bad)
			requireSampleCode(t, err, "inconsistent_history")
		})
	}
	for _, bad := range [][]HistoryPage{pages[:1], make([]HistoryPage, 25), append(slices.Clone(pages), pages[1])} {
		_, err := InstallHistory(t.Context(), f.root, f.id, bad)
		requireSampleCode(t, err, "invalid_request")
	}
	if files, err := os.ReadDir(filepath.Join(f.root, historyManifests)); !errors.Is(err, os.ErrNotExist) && (err != nil || len(files) != 0) {
		t.Fatal("invalid history was installed", err)
	}
}

func TestHistoryReceiptIntegrity(t *testing.T) {
	f := newHistoryFixture(t, false)
	pages := f.pages(t)
	h, err := InstallHistory(t.Context(), f.root, f.id, pages)
	if err != nil {
		t.Fatal(err)
	}
	// Re-hashing a changed manifest cannot repair a disagreement with the
	// expected endpoint, raw body, decoded publisher count or row count.
	for name, change := range map[string]func(*HistoryManifest){
		"version":    func(m *HistoryManifest) { m.Version = "unknown" },
		"rows":       func(m *HistoryManifest) { m.Pages[1].Rows++ },
		"count":      func(m *HistoryManifest) { m.Pages[0].Total = count(20) },
		"offset":     func(m *HistoryManifest) { m.Pages[1].Query.Offset++ },
		"order":      func(m *HistoryManifest) { m.Pages[1].Query.Order = "early" },
		"bytes":      func(m *HistoryManifest) { m.Pages[1].Source.Bytes++ },
		"date":       func(m *HistoryManifest) { m.Pages[1].Source.AccessDate = "invalid" },
		"endpoint":   func(m *HistoryManifest) { m.Pages[1].Source.URL += "&other=true" },
		"redirect":   func(m *HistoryManifest) { m.Pages[1].Source.ResolvedURL = m.Pages[1].Source.URL },
		"extract":    func(m *HistoryManifest) { m.Pages[1].Source.Extract = &Extract{} },
		"wrong body": func(m *HistoryManifest) { m.Pages[1].Source.SHA256 = m.Pages[2].Source.SHA256 },
	} {
		t.Run(name, func(t *testing.T) {
			m := h.Manifest
			m.Pages = slices.Clone(m.Pages)
			change(&m)
			raw, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			id, err := putHistoryBytes(f.root, historyManifests, raw, maxOutput)
			if err != nil {
				t.Fatal(err)
			}
			_, err = ReadHistory(t.Context(), f.root, id)
			requireSampleCode(t, err, "digest_mismatch")
		})
	}
	_, err = ReadHistory(t.Context(), f.root, "../outside")
	requireSampleCode(t, err, "invalid_request")
	// Never fall back to a valid history when a sample at the same ID is corrupt.
	if err := os.WriteFile(filepath.Join(f.root, sampleDir, h.ID+".json"), []byte("bad"), 0400); err != nil {
		t.Fatal(err)
	}
	_, _, err = ReadSampleSet(t.Context(), f.root, h.ID)
	requireSampleCode(t, err, "digest_mismatch")
	body := filepath.Join(f.root, historyBodies, pages[1].Source.SHA256+".json")
	b, err := os.ReadFile(body)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(body, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(body, append(b, ' '), 0400); err != nil {
		t.Fatal(err)
	}
	_, err = ReadHistory(t.Context(), f.root, h.ID)
	requireSampleCode(t, err, "digest_mismatch")
	_, err = putHistoryBytes(f.root, historyBodies, b, maxResponse)
	requireSampleCode(t, err, "digest_mismatch")
}

func TestHistoryStorageGuards(t *testing.T) {
	root := t.TempDir()
	data := []byte("[]\n")
	id, err := putHistoryBytes(root, historyBodies, data, len(data))
	if err != nil {
		t.Fatal(err)
	}
	_, err = historyBytes(root, historyBodies, "../"+id, maxResponse)
	requireSampleCode(t, err, "invalid_request")
	_, err = historyBytes(root, historyBodies, id, len(data)-1)
	requireSampleCode(t, err, "digest_mismatch")
	_, err = putHistoryBytes(root, historyBodies, data, len(data)-1)
	requireSampleCode(t, err, "budget_exceeded")
	other := t.TempDir()
	if err := os.Symlink(filepath.Join(root, historyBodies), filepath.Join(other, historyBodies)); err != nil {
		t.Fatal(err)
	}
	_, err = historyBytes(other, historyBodies, id, maxResponse)
	requireSampleCode(t, err, "history_not_found")
	_, err = putHistoryBytes(other, historyBodies, data, maxResponse)
	requireSampleCode(t, err, "store_error")
	path := filepath.Join(root, historyBodies, id+".json")
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".bak", path); err != nil {
		t.Fatal(err)
	}
	_, err = historyBytes(root, historyBodies, id, maxResponse)
	requireSampleCode(t, err, "history_not_found")
}
