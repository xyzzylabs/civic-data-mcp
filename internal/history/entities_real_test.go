package history

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// Optional offline QA. The metadata input contains only the five extracted
// field arrays and an archive key from each search_archive result.
func TestEntityLocalRegister(t *testing.T) {
	path := os.Getenv("CIVIC_HISTORY_ICGC")
	if path == "" {
		t.Skip("supply the ICGC wpyq-we8x export from docs/power.md")
	}
	root := t.TempDir()
	ref, err := ImportReference(root, path)
	if err != nil || ref.Dataset != centresID || ref.Rows != 947 || ref.Access != entityRegisterDate {
		t.Fatal("unexpected municipality register", ref, err)
	}
	regs, err := loadReferences(root)
	if err != nil || len(regs.places) != ref.Rows {
		t.Fatal("register unavailable", err)
	}
	rows := regs.places
	x := newEntityIndex(rows)
	for _, r := range append(rows, reviewedMunicipalities...) {
		items := x.extractEntities("coverage", r.Name)
		if len(items) != 1 || items[0].Code != r.Code || items[0].Name != r.Name || items[0].Text != r.Name {
			t.Errorf("%s => %+v", r.Name, items)
		}
	}
	samples := os.Getenv("CIVIC_HISTORY_METADATA")
	if samples == "" {
		return
	}
	b, err := os.ReadFile(samples)
	if err != nil {
		t.Fatal(err)
	}
	var records []struct{ Titles, Subjects, Creators, Publishers, Coverage []string }
	if err := json.Unmarshal(b, &records); err != nil {
		t.Fatal(err)
	}
	for _, idx := range []*entityIndex{newEntityIndex(nil), x} {
		codes := map[string]bool{}
		orgs := map[string]int{}
		matched := map[string]int{}
		for _, r := range records {
			found := map[string]bool{}
			for field, values := range map[string][]string{"titles": r.Titles, "subjects": r.Subjects, "publishers": r.Publishers, "coverage": r.Coverage, "creators": r.Creators} {
				for _, value := range values {
					for _, e := range idx.extractEntities(field, value) {
						if !strings.Contains(value, e.Text) || e.Field != field {
							t.Fatal("wrong field or span")
						}
						if e.Kind == "municipality" {
							if field == "publishers" || field == "creators" {
								t.Fatal("attribution treated as a municipality")
							}
							codes[e.Code] = true
						} else {
							orgs[e.Name]++
						}
						found[e.Kind] = true
					}
				}
			}
			for k := range found {
				matched[k]++
			}
		}
		t.Log("records", len(records), "matched", matched, "distinct codes", len(codes), "distinct organization labels", len(orgs))
	}
}
