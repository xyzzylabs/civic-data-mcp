package portals

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

// Synthetic data follows the AOC batch framing observed on 2026-12-23.
// https://dadesobertes.seu-e.cat/dataset/1243712e-0e1c-4ed9-8cfa-febbcb9e117a/resource/3e69eaf7-0653-4f52-b8a2-a975b1a31987/download/liquidacio_del_pressupost_economic_i_per_programes.csv
func TestAOCBatchBOM(t *testing.T) {
	const header = "\ufeff\"_id\",\"name\"\r\n"
	const row = "\"1\",\"a\r\n\ufeffb\"\r\n"
	block := strings.Repeat(row, 100)
	tail := "\ufeff\"002\",\"x,y\"\n"
	raw := []byte(header + block + "\ufeff" + block + tail)
	copyRaw := bytes.Clone(raw)
	q := Request{Portal: "aoc", Limit: 2, Offset: 199}
	got, err := fileRows(raw, "CSV", q)
	if err != nil || got.Total == nil || *got.Total != 201 || got.More || len(got.Rows) != 2 || got.Rows[0]["name"] != "a\n\ufeffb" || got.Rows[1]["_id"] != "002" || got.Rows[1]["name"] != "x,y" || !strings.Contains(got.Note, "batch") || !bytes.Equal(raw, copyRaw) {
		t.Fatal(got, err)
	}
	q.Offset = 0
	q.Columns = []string{"name"}
	q.Filters = map[string]string{"_id": "002"}
	got, err = fileRows(raw, "CSV", q)
	if err != nil || *got.Total != 1 || len(got.Rows) != 1 || len(got.Rows[0]) != 1 || got.Rows[0]["name"] != "x,y" {
		t.Fatal(got, err)
	}
	for _, limits := range [][2]int{{200, 402}, {201, 401}} {
		if _, err := decodeFile(raw, "CSV", q, limits[0], limits[1], false); err == nil || err.(*snapshot.Error).Code != "budget_exceeded" {
			t.Fatal("ignored CSV limits across batches", err)
		}
	}
	got, err = fileRows([]byte(header+block+"\ufeffvalue,ok\n"), "csv", Request{Portal: "aoc", Offset: 100, Limit: 1})
	if err != nil || got.Note != "" || len(got.Rows) != 1 || got.Rows[0]["_id"] != "\ufeffvalue" {
		t.Fatal("altered valid unquoted data", got, err)
	}
}

func TestAOCBatchBOMRejectsAmbiguousInput(t *testing.T) {
	const header = "\ufeff\"_id\",\"name\"\n"
	const row = "\"1\",\"ok\"\n"
	block := strings.Repeat(row, 100)
	for _, tc := range []struct{ portal, raw string }{
		{"girona", header + block + "\ufeff" + row},
		{"aoc", strings.TrimPrefix(header, "\ufeff") + block + "\ufeff" + row},
		{"aoc", strings.Replace(header, "_id", "other", 1) + block + "\ufeff" + row},
		{"aoc", header + row + "\ufeff" + row},
		{"aoc", header + block + "\ufeff\"x\",\"ok\"\n"},
		{"aoc", header + block + "\ufeff\"2\",\"ok\",\"extra\"\n"},
		{"aoc", header + block + "\ufeff\"2\",\"unclosed\n"},
		{"aoc", header + block + "\ufeff" + row + "\"3\",\"bad\"quote\n"},
	} {
		if _, err := fileRows([]byte(tc.raw), "csv", Request{Portal: tc.portal, Limit: 1}); err == nil {
			t.Fatal("accepted ambiguous CSV", tc.portal)
		}
	}
	if _, err := LocalTable([]byte(header+block+"\ufeff"+row), "csv", nil); err == nil {
		t.Fatal("applied AOC rules to an unknown file")
	}
}

// AOC Arbrat viari uses FID and fid for distinct text and numeric fields.
// https://dadesobertes.seu-e.cat/api/3/action/datastore_search?limit=5&offset=0&resource_id=1239e017-9872-48ae-85e9-b23de866913e&sort=_id+asc
// Accessed 2026-12-23.
func TestCKANExactRecordKeys(t *testing.T) {
	const raw = `{"success":true,"result":{"resource_id":"r","limit":1,"total":1,"offset":0,"fields":[{"id":"FID","type":"text"},{"id":"fid","type":"numeric"}],"records":[{"FID":"item.5","fid":5}]}}`
	var data = raw
	fetch := func(context.Context, string) ([]byte, error) { return []byte(data), nil }
	q := Request{Portal: "aoc", ResourceID: "r", Limit: 1}
	got, err := ckanRows(t.Context(), fetch, "", q)
	if err != nil || len(got.Rows) != 1 || got.Rows[0]["FID"] != "item.5" || got.Rows[0]["fid"] != json.Number("5") {
		t.Fatal(got, err)
	}
	if tabular.UniqueJSON([]byte(raw)) || tabular.UniqueJSON([]byte(`[{"FID":"item.5","fid":5}]`)) {
		t.Fatal("relaxed normal JSON validation")
	}
	if err := ckanRead(t.Context(), fetch, "", new(ckanPackage)); err == nil {
		t.Fatal("allowed case collision in non-DataStore response")
	}
	for _, pair := range [][2]string{
		{`"fid":5`, `"fid":5,"FID":"dupe"`},
		{`"fid":5`, `"fid":5,"f\u0069d":7`},
		{`"fid":5`, `"Fid":5`},
		{`"fid":5`, `"fid":{"X":1,"x":2}`},
		{`"success":true`, `"SUCCESS":false,"success":true`},
		{`"total":1`, `"TOTAL":0,"total":1`},
		{`"id":"FID"`, `"ID":"bad","id":"FID"`},
		{`"offset":0`, `"extra":[{"X":1,"x":2}],"offset":0`},
		{`"records":`, `"Records":`},
		{`"result":`, `"other":{"records":[{"X":1,"x":2}]},"result":`},
	} {
		data = strings.Replace(raw, pair[0], pair[1], 1)
		if _, err := ckanRows(t.Context(), fetch, "", q); err == nil {
			t.Errorf("accepted collision or unpublished name in %s", pair[1])
		}
	}
}

func TestDibaPublishedCSVExports(t *testing.T) {
	const base = "https://opendata.diba.cat/export?dataset="
	for _, key := range []string{"dades_portals", "actes_politics_municipals", "actes_politics_municipals_historic", "grups_interes_municipals"} {
		raw := base + key
		if mode, url := dibaRoute(raw, "CSV"); mode != "csv" || url != raw || !permitted("diba", url) || permitted("aoc", url) {
			t.Errorf("wrong scope for %s", raw)
		}
		if mode, _ := dibaRoute(raw, "JSON"); mode != "metadata" {
			t.Fatal("mismatched format")
		}
	}
	for _, raw := range []string{base + "unknown", base + "dades_portals&dataset=other", base + "dades_portals#link", base + "dades_portals/..", base + "dades%5Fportals", "https://user@opendata.diba.cat/export?dataset=dades_portals"} {
		if mode, _ := dibaRoute(raw, "CSV"); mode != "metadata" {
			t.Errorf("accepted unexpected URL %s", raw)
		}
	}
}
