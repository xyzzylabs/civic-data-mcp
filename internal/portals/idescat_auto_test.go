package portals

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func testIdescatTable(levels ...string) string {
	var children []string
	for _, l := range levels {
		children = append(children, fmt.Sprintf(`{"class":"dataset","label":"%s","href":"%s/a/11/22/%s"}`, l, idescatBase, l))
	}
	return fmt.Sprintf(`{"version":"2.0","class":"collection","href":"%s/a/11/22","label":"Test","link":{"item":[%s]}}`, idescatBase, strings.Join(children, ","))
}
func testIdescatMunicipality() string {
	return strings.ReplaceAll(strings.Replace(idescatCells, `"class":"dataset"`, `"class":"dataset","role":{"geo":["MUN"],"time":["YEAR"]}`, 1), "001", "080193")
}
func TestAutomaticIdescatSelection(t *testing.T) {
	for _, tc := range []struct {
		levels         []string
		prefer         string
		strict         bool
		path, division string
		broader        bool
	}{
		{[]string{"cat", "mun"}, "080193", false, "mun/data?MUN=080193", "mun", false},
		{[]string{"mun", "cat"}, "", true, "mun/data?MUN=080193", "mun", false},
		{[]string{"mun", "cat"}, "", false, "cat/data", "cat", false},
		{[]string{"cat", "at"}, "080193", false, "at/data", "at", true},
		{[]string{"cat"}, "080193", false, "cat/data", "cat", true},
	} {
		q := Request{Portal: "idescat", DatasetID: "a/11/22", Limit: 2, PreferredMunicipality: tc.prefer}
		if tc.strict {
			q.Filters = map[string]string{"MUN": "080193"}
		}
		answers := []string{testIdescatTable(tc.levels...), testIdescatMunicipality()}
		if tc.division != "mun" {
			answers[1] = strings.NewReplacer("/mun/data?MUN=080193", "/"+tc.path, "MUN", strings.ToUpper(tc.division), "080193", "TOTAL").Replace(answers[1])
		}
		urls := []string{idescatBase + "/a/11/22", idescatBase + "/a/11/22/" + tc.path}
		i := 0
		out, err := idescat(t.Context(), "query", q, func(_ context.Context, u string) ([]byte, error) {
			if i >= len(urls) || u != urls[i] {
				t.Fatalf("unexpected URL %s", u)
			}
			i++
			return []byte(answers[i-1]), nil
		})
		if err != nil || i != 2 || out.IdescatSelection == nil || out.IdescatSelection.Broader != tc.broader || out.IdescatSelection.Division != tc.division {
			t.Fatal(tc, out, err)
		}
	}
}

func TestAutomaticIdescatNoSilentWidening(t *testing.T) {
	for _, filters := range []map[string]string{{"MUN": "080193"}, {"MUN": "080193", "CAT": "TOTAL"}, {"MUN": "bad&x=1"}} {
		q := Request{Portal: "idescat", DatasetID: "a/11/22", Filters: filters, Limit: 1}
		if _, err := idescat(t.Context(), "query", q, idescatFixture(t, "/a/11/22", testIdescatTable("cat"))); err == nil {
			t.Fatal(filters)
		}
	}
	for _, raw := range []string{
		strings.Replace(testIdescatMunicipality(), `"geo":["MUN"]`, `"geo":["CAT"]`, 1),
		strings.Replace(testIdescatMunicipality(), `"time":["YEAR"]`, `"time":["NONE"]`, 1),
		strings.ReplaceAll(testIdescatMunicipality(), "080193", "431482"),
	} {
		_, err := idescat(t.Context(), "query", Request{Portal: "idescat", DatasetID: "a/11/22", PreferredMunicipality: "080193", Limit: 2}, func(_ context.Context, u string) ([]byte, error) {
			if u == idescatBase+"/a/11/22" {
				return []byte(testIdescatTable("mun", "cat")), nil
			}
			return []byte(raw), nil
		})
		if err == nil {
			t.Fatal("accepted inconsistent dimensions or municipality")
		}
	}
	for _, v := range []string{"80193", "08019x", "999999", "000000"} {
		if validate("query", &Request{Portal: "idescat", DatasetID: "a/11/22", PreferredMunicipality: v}) == nil {
			t.Fatal(v)
		}
	}
}
func TestIdescatCubeReplay(t *testing.T) {
	root := t.TempDir()
	q := Request{Portal: "idescat", DatasetID: "a/11/22", PreferredMunicipality: "080193", Limit: 1, Offset: 1}
	result, inputs, err := execute(t.Context(), "query", q, func(_ context.Context, u string) (payload, error) {
		data := []byte(testIdescatMunicipality())
		if u == idescatBase+"/a/11/22" {
			data = []byte(testIdescatTable("cat", "mun"))
		}
		return payload{Source{URL: u, SHA256: snapshot.Hash(data), Bytes: len(data), AccessDate: "2025-01-01"}, data}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := save(root, result, inputs)
	if err != nil {
		t.Fatal(err)
	}
	hit, err := SearchIdescat(t.Context(), root, IdescatSearchRequest{Division: "mun", Query: "a/11/22"})
	if err != nil || hit.Total != 1 || hit.Hits[0].CaptureID != p.CaptureID || hit.Hits[0].Cells != 4 {
		t.Fatal(hit, err)
	}
	full, err := ReplayIdescatCube(t.Context(), root, Lookup{ID: p.CaptureID})
	if err != nil || full.More || len(full.Rows) != 4 || full.Rows[0]["value"] != 0.0 || full.Rows[2]["value"] != nil || full.Rows[2]["status"] != ".." || full.Request.Filters["MUN"] != "080193" {
		t.Fatal(full, err)
	}
	for _, off := range []int{0, 2, 4, 50} {
		page, e := ReadIdescat(t.Context(), root, IdescatReadRequest{CaptureID: p.CaptureID, Limit: 2, Offset: off})
		if e != nil || page.Total != 4 || len(page.Rows) != max(0, min(2, 4-off)) || (page.Next != nil) != (off == 0) {
			t.Fatal(page, e)
		}
	}
	name := filepath.Join(root, pages, p.CaptureID+".json")
	if err := os.Chmod(name, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReplayIdescatCube(t.Context(), root, Lookup{ID: p.CaptureID}); err == nil {
		t.Fatal("modified receipt accepted")
	}
	if _, err := SearchIdescat(t.Context(), root, IdescatSearchRequest{}); err == nil {
		t.Fatal("unverified result offered")
	}
}
