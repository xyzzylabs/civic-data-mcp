package portals

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func idescatFixture(t *testing.T, want string, doc string) Fetch {
	t.Helper()
	return func(_ context.Context, endpoint string) ([]byte, error) {
		t.Helper()
		if endpoint != idescatBase+want {
			t.Fatalf("unexpected Idescat request %q, wanted %q", endpoint, idescatBase+want)
		}
		return []byte(doc), nil
	}
}

const idescatCollection = `{"version":"2.0","class":"collection","href":"https://api.idescat.cat/taules/v2","label":"Estadístiques",
 "link":{"item":[{"class":"collection","label":"Població","href":"https://api.idescat.cat/taules/v2/a"},
 {"class":"collection","label":"Població B","href":"https://api.idescat.cat/taules/v2/b"}]}}`

const idescatCells = `{"version":"2.0","class":"dataset","href":"https://api.idescat.cat/taules/v2/a/11/22/mun/data?MUN=001","label":"Table","source":"Example",
 "size":[2,1,2],"id":["YEAR","MUN","TYPE"],
 "dimension":{"YEAR":{"category":{"index":{"2022":1,"2021":0}},"extension":{"status":{"2022":"p"}}},
 "MUN":{"category":{"index":["001"],"label":{"001":"Example town"}}},
 "TYPE":{"category":{"index":["M","F"],"unit":{"M":{"decimals":0},"F":{"decimals":0}}}}},
 "value":[0,1,null,3],"status":{"2":".."},"extension":{"status":{"label":{"..":"unknown"}}}}`

func TestIdescatCollections(t *testing.T) {
	q := Request{Query: "poblacio", Limit: 1}
	out, err := idescat(t.Context(), "search", q, idescatFixture(t, "", idescatCollection))
	if err != nil || len(out.Datasets) != 1 || *out.Total != 2 || !out.More || out.Datasets[0].ID != "a" {
		t.Fatal(out, err)
	}
	q.Offset = 1
	out, err = idescat(t.Context(), "search", q, idescatFixture(t, "", idescatCollection))
	if err != nil || len(out.Datasets) != 1 || out.More || out.Datasets[0].ID != "b" {
		t.Fatal(out, err)
	}
	for _, bad := range []string{"https://example.org/a", idescatBase + "/a/22", idescatBase + "/b", idescatBase + "/a?x=3"} {
		if _, err := idescat(t.Context(), "search", q, idescatFixture(t, "", strings.Replace(idescatCollection, idescatBase+"/a", bad, 1))); err == nil {
			t.Fatal("accepted invalid child", bad)
		}
	}
}

func TestIdescatDimensionsAndCells(t *testing.T) {
	q := Request{DatasetID: "a/11/22/mun", Limit: 2, ResourceID: "YEAR"}
	meta := strings.Replace(idescatCells, "/data?MUN=001", "", 1)
	out, err := idescat(t.Context(), "describe", q, idescatFixture(t, "/a/11/22/mun", meta))
	if err != nil || len(out.Rows) != 2 || out.Rows[0]["code"] != "2021" || out.Rows[1]["status"] != "p" {
		t.Fatal(out, err)
	}
	q.ResourceID = ""
	q.Filters = map[string]string{"MUN": "001"}
	fetch := idescatFixture(t, "/a/11/22/mun/data?MUN=001", idescatCells)
	out, err = idescat(t.Context(), "query", q, fetch)
	if err != nil || !out.More || *out.Total != 4 || len(out.Rows) != 2 || out.Rows[0]["value"] != 0.0 || out.Rows[0]["MUN_label"] != "Example town" || out.Rows[1]["TYPE"] != "F" || out.Rows[1]["TYPE_unit"] == nil {
		t.Fatal(out, err)
	}
	q.Offset = 2
	q.Columns = []string{"YEAR", "YEAR_status", "value", "status", "status_label"}
	out, err = idescat(t.Context(), "query", q, fetch)
	if err != nil || out.More || len(out.Rows) != 2 || len(out.Rows[0]) != 5 || out.Rows[0]["value"] != nil || out.Rows[0]["YEAR_status"] != "p" || out.Rows[0]["status_label"] != "unknown" || out.Rows[1]["value"] != 3.0 {
		t.Fatal(out, err)
	}
	q.Columns = nil
	for _, bad := range []string{
		strings.Replace(idescatCells, "001\"]", "002\"]", 1),
		strings.Replace(idescatCells, "2,1,2", "2,1,3", 1),
		strings.Replace(idescatCells, `"2021":0`, `"2021":1`, 1),
		strings.Replace(idescatCells, `"2":".."`, `"4":".."`, 1),
		strings.Replace(idescatCells, "0,1,null,3", "0,1,3", 1),
		strings.Replace(idescatCells, "/a/11", "/b/11", 1),
	} {
		if _, err := idescat(t.Context(), "query", q, idescatFixture(t, "/a/11/22/mun/data?MUN=001", bad)); err == nil {
			t.Fatal("accepted inconsistent cube", bad)
		}
	}
}

func TestIdescatTechnologyLevel(t *testing.T) {
	// comtec/22177/22 uses this exact spelling. Do not normalize its field name.
	cells := strings.ReplaceAll(idescatCells, "TYPE", "nivtec")
	q := Request{DatasetID: "a/11/22/mun", Limit: 2, ResourceID: "nivtec"}
	meta := strings.Replace(cells, "/data?MUN=001", "", 1)
	out, err := idescat(t.Context(), "describe", q, idescatFixture(t, "/a/11/22/mun", meta))
	if err != nil || len(out.Rows) != 2 || out.Rows[0]["code"] != "M" {
		t.Fatal(out, err)
	}
	q.ResourceID = ""
	q.Columns = []string{"nivtec", "value"}
	out, err = idescat(t.Context(), "query", q, idescatFixture(t, "/a/11/22/mun/data", cells))
	if err != nil || len(out.Rows) != 2 || out.Rows[1]["nivtec"] != "F" {
		t.Fatal(out, err)
	}
	q.Filters = map[string]string{"nivtec": "M"}
	if _, err := idescat(t.Context(), "query", q, idescatFixture(t, "/a/11/22/mun/data?nivtec=M", cells)); err == nil {
		t.Fatal("accepted ignored technology filter")
	}
}

func TestIdescatRejectInputBeforeFetch(t *testing.T) {
	never := func(context.Context, string) ([]byte, error) { t.Fatal("unexpected request"); return nil, nil }
	for _, id := range []string{"a", "a/11", "a/mun", "a/11/22/mun/data", "a/../22/mun", "https://example.org", "a/11/22/mun?x=3", "a/11/22//mun", "a/11/22/mun#frag"} {
		if _, err := idescat(t.Context(), "query", Request{DatasetID: id}, never); err == nil {
			t.Fatal(id)
		}
	}
	for _, filters := range []map[string]string{{"_LAST_": "1"}, {"lang": "en"}, {"value": "0"}, {"nivtec_label": "X"}, {"MUN": "001,002"}, {"YEAR": "2025&x=3"}, {"SEX": ""}} {
		if _, err := idescat(t.Context(), "query", Request{DatasetID: "a/11/22/mun", Filters: filters}, never); err == nil {
			t.Fatal(filters)
		}
	}
}

// Offline regression against the 2026-12-23 catalogue and aggregate samples.
// Collection nodes are not counted as individual queryable tables.
func TestIdescatCapturedCatalogue(t *testing.T) {
	root := os.Getenv("CIVIC_IDESCAT_CAPTURE")
	if root == "" {
		t.Skip("set CIVIC_IDESCAT_CAPTURE to the Idescat audit directory")
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(root, name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	browse := func(id, name string) []Dataset {
		op, suffix := "describe", "/"+id
		if id == "" {
			op, suffix = "search", ""
		}
		doc := read(name)
		var rows []Dataset
		for {
			out, err := idescat(t.Context(), op, Request{DatasetID: id, Offset: len(rows), Limit: 20}, idescatFixture(t, suffix, doc))
			if err != nil {
				t.Fatalf("%s: %v", id, err)
			}
			rows = append(rows, out.Datasets...)
			if !out.More {
				if len(rows) != *out.Total {
					t.Fatal("inconsistent page count", id)
				}
				return rows
			}
			if len(out.Datasets) != 20 {
				t.Fatal("incomplete page", id)
			}
		}
	}
	roots := browse("", "root")
	nodes := map[string]bool{}
	for _, stat := range roots {
		for _, node := range browse(stat.ID, "families/"+stat.ID) {
			if nodes[node.ID] {
				t.Fatal("duplicate node", node.ID)
			}
			nodes[node.ID] = true
		}
	}
	if len(roots) != 37 || len(nodes) != 2220 || !nodes["pmh/446"] {
		t.Fatal(len(roots), len(nodes))
	}
	tables := browse("pmh/446", "pmh-node")
	if len(tables) != 1 || tables[0].ID != "pmh/446/477" || len(browse(tables[0].ID, "pmh-table")) != 8 {
		t.Fatal("unexpected PMH hierarchy")
	}
	q := Request{DatasetID: "pmh/446/477/mun", ResourceID: "SEX", Limit: 3}
	out, err := idescat(t.Context(), "describe", q, idescatFixture(t, "/"+q.DatasetID, read("pmh-meta")))
	if err != nil || len(out.Rows) != 3 || out.Rows[2]["code"] != "TOTAL" {
		t.Fatal(err, out)
	}
	q.ResourceID = ""
	q.Filters = map[string]string{"YEAR": "2025", "MUN": "080193"}
	out, err = idescat(t.Context(), "query", q, idescatFixture(t, "/"+q.DatasetID+"/data?MUN=080193&YEAR=2025", read("pmh-barcelona")))
	if err != nil || len(out.Rows) != 3 || out.Rows[2]["value"] != 1731649.0 || out.Rows[2]["MUN_label"] != "Barcelona" {
		t.Fatal(err, out)
	}
	q = Request{DatasetID: "pmh/446/477/com", Filters: map[string]string{"YEAR": "2022"}, Offset: 63, Limit: 3}
	out, err = idescat(t.Context(), "query", q, idescatFixture(t, "/"+q.DatasetID+"/data?YEAR=2022", read("pmh-counties")))
	if err != nil || len(out.Rows) != 3 || *out.Total != 132 || out.Rows[0]["value"] != nil || out.Rows[0]["status"] != ".." || out.Rows[0]["status_label"] == "" {
		t.Fatal(err, out)
	}
	q = Request{DatasetID: "pmh/446/477/cat", Offset: 86, Limit: 3}
	out, err = idescat(t.Context(), "query", q, idescatFixture(t, "/"+q.DatasetID+"/data", read("pmh-catalonia")))
	if err != nil || len(out.Rows) != 1 || *out.Total != 87 || out.More || out.Rows[0]["YEAR"] != "2026" {
		t.Fatal(err, out)
	}
}
