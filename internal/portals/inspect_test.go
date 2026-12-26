package portals

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifiedFileSlices(t *testing.T) {
	root := t.TempDir()
	req := Request{Portal: "girona", DatasetID: ckanPID, ResourceID: ckanRID, Limit: 1, Columns: []string{"year"}, Filters: map[string]string{"city": "A"}}
	page, inputs, err := execute(t.Context(), "query", req, func(_ context.Context, url string) (payload, error) {
		data := "city,year\nA,2019\nB,2020\nA,2021\nA,2022\n"
		if strings.Contains(url, "package_show") {
			data = string(ckanSuccess(ckanFixture(fmt.Sprintf(`{"id":%q,"format":"CSV","url":"https://cdn.girona.cat/umat/file.csv"}`, ckanRID))))
		}
		return odsTestInput(url, data), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	page, err = save(root, page, inputs)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReplayFileSlice(t.Context(), root, page, 1, 1)
	if err != nil || len(got.Rows) != 1 || len(got.Rows[0]) != 1 || got.Rows[0]["year"] != "2021" || got.NextOffset == nil || *got.NextOffset != 2 || *got.Total != 3 {
		t.Fatal(got, err)
	}
	got, err = ReplayFileSlice(t.Context(), root, page, 2, 1000)
	if err != nil || got.More || got.NextOffset != nil || len(got.Rows) != 1 || got.Rows[0]["year"] != "2022" {
		t.Fatal(got, err)
	}
	for _, bad := range [][2]int{{0, 0}, {-1, 5}, {0, 1001}, {100000, 5}} {
		if _, err := ReplayFileSlice(t.Context(), root, page, bad[0], bad[1]); err == nil {
			t.Fatal(bad)
		}
	}
	forged := page
	forged.Request.Filters = nil
	if _, err := ReplayFileSlice(t.Context(), root, forged, 0, 1); err == nil {
		t.Fatal("dropped filter")
	}
	path := filepath.Join(root, pages, page.CaptureID+".json")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReplayFileSlice(t.Context(), root, page, 0, 1); err == nil {
		t.Fatal("changed capture")
	}
}
