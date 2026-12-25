package sourcedir

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRevisionFields(t *testing.T) {
	for _, tc := range []struct {
		api, raw string
		want     []Revision
	}{
		{"ckan", `{"success":true,"result":{"count":1,"results":[{"id":"a","metadata_modified":"2024-08-03T07:02:01.123456","last_modified":"2023-02-01","resources":[{"id":"one","last_modified":"2024-08-02"},{"id":"two","last_modified":"2024-08-01T22:43:15.800+02:00"}]}]}}`, []Revision{
			{"metadata_modified", "2024-08-03T07:02:01.123456", "metadata", ""},
			{"resources[0].last_modified", "2024-08-02", "resource", "one"},
			{"resources[1].last_modified", "2024-08-01T22:43:15.800+02:00", "resource", "two"},
		}},
		{"socrata", `{"resultSetSize":1,"results":[{"resource":{"id":"a","metadata_updated_at":"2024-03-16T21:24:11.000Z","updatedAt":"2024-03-17","data_updated_at":"2024-03-15T21:24:11.999Z"},"data_updated_at":"2021-08-01"}]}`, []Revision{
			{"resource.data_updated_at", "2024-03-15T21:24:11.999Z", "data", ""},
			{"resource.metadata_updated_at", "2024-03-16T21:24:11.000Z", "metadata", ""},
			{"resource.updatedAt", "2024-03-17", "unknown", ""},
		}},
		{"opendatasoft", `{"total_count":1,"results":[{"dataset_id":"b","metas":{"default":{"modified":"2024-01-03","data_processed":"2024-01-01","metadata_processed":"2024-01-02"}}}]}`, []Revision{
			{"metas.default.metadata_processed", "2024-01-02", "metadata", ""},
			{"metas.default.data_processed", "2024-01-01", "unknown", ""},
			{"metas.default.modified", "2024-01-03", "unknown", ""},
		}},
	} {
		t.Run(tc.api, func(t *testing.T) {
			root := t.TempDir()
			id := importFile(t, root, tc.raw, source)
			rows, receipt, err := Entries(t.Context(), root, id)
			if err != nil || len(rows) != 1 || rows[0].API != tc.api || !slices.Equal(rows[0].Revisions, tc.want) {
				t.Fatal(rows, err)
			}
			public, err := discover(t.Context(), root, Request{DirectoryID: id})
			if err != nil || hash(receipt) != id || len(public.Rows) != 1 || hash(rows) != hash(public.Rows) || len(public.Rows[0].Revisions) != 0 {
				t.Fatal("revision evidence changed public discovery", err)
			}
			if err := os.WriteFile(filepath.Join(root, folder, id, "source.json"), []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			if got, _, err := Entries(t.Context(), root, id); err == nil || got != nil {
				t.Fatal("returned unverified revisions")
			}
		})
	}
}

func TestRevisionExtractionBounds(t *testing.T) {
	const date = "2024-04-04"
	r := Row{API: "ckan"}
	r.readRevisions(object{"resources": []any{
		object{"id": "duplicate", "last_modified": date}, object{"id": "duplicate"},
		object{"last_modified": date},
		object{"id": "pointer?key=hidden", "last_modified": date},
		object{"id": strings.Repeat("x", 129), "last_modified": date},
		object{"id": "with\ncontrol", "last_modified": date},
		object{"id": "one", "last_modified": date},
	}})
	if !slices.Equal(r.Revisions, []Revision{{"resources[6].last_modified", date, "resource", "one"}}) {
		t.Fatal(r.Revisions)
	}
	oversized := make([]any, maxRevisionResources+1)
	oversized[0] = object{"id": "one", "last_modified": date}
	r = Row{API: "ckan"}
	r.readRevisions(object{"metadata_modified": date, "resources": oversized})
	if !slices.Equal(r.Revisions, []Revision{{"metadata_modified", date, "metadata", ""}}) {
		t.Fatal("oversized resource selection retained", r.Revisions)
	}
	for _, bad := range []any{nil, true, 12345, date + "\n", date + " (local)", strings.Repeat("1", 36), object{"value": date}, "2024-02-01T01:00:00Z?token=x"} {
		r = Row{API: "socrata"}
		r.readRevisions(object{"resource": object{"updatedAt": date, "data_updated_at": bad}})
		if !slices.Equal(r.Revisions, []Revision{{"resource.updatedAt", date, "unknown", ""}}) {
			t.Fatal("promoted an ambiguous timestamp", r.Revisions)
		}
	}
}

func TestRevisionSaved(t *testing.T) {
	root := os.Getenv("CIVIC_DIRECTORY_STORE")
	if root == "" {
		t.Skip("set CIVIC_DIRECTORY_STORE to a saved publisher directory store")
	}
	ids, err := names(root, folder, "")
	if err != nil || len(ids) == 0 {
		t.Fatal("expected saved directory documents", err)
	}
	total, withTime, links, linkedResources := 0, 0, 0, 0
	fields, byKind := map[string]int{}, map[string]int{}
	recordCounts := make(map[[2]string]int)
	observedCounts := 0
	differentCounts := make(map[[2]string]bool)
	for _, id := range ids {
		rows, rec, err := Entries(t.Context(), root, id)
		if err != nil || len(rows) != rec.Entries {
			t.Fatal(id, err)
		}
		total += len(rows)
		for _, row := range rows {
			if row.Records != nil {
				if row.API != "opendatasoft" || *row.Records < 0 {
					t.Fatal("invalid provider count", row.ID)
				}
				observedCounts++
				key := [2]string{rec.URL, row.ID}
				if prior, ok := recordCounts[key]; ok && prior != *row.Records {
					differentCounts[key] = true
				}
				recordCounts[key] = *row.Records
			}
			if len(row.Revisions) > 0 {
				withTime++
			}
			if len(row.Upstream) > 0 {
				links++
			}
			if len(row.Revisions) > maxRevisionResources+1 {
				t.Fatal("revision limit exceeded", row.ID)
			}
			seen := map[string]bool{}
			seenResource := map[string]bool{}
			kinds := map[string]bool{}
			for _, r := range row.Revisions {
				if r.Field == "" || !revisionStamp.MatchString(r.Value) || seen[r.Field] || (r.Kind == "resource") != (r.ResourceID != "") {
					t.Fatal("bad revision evidence", row.ID)
				}
				seen[r.Field] = true
				if r.ResourceID != "" {
					if !revisionResourceID.MatchString(r.ResourceID) || seenResource[r.ResourceID] {
						t.Fatal("ambiguous resource evidence", row.ID)
					}
					seenResource[r.ResourceID] = true
				}
				fields[r.Kind]++
				kinds[r.Kind] = true
			}
			if len(row.Upstream) > 0 && kinds["resource"] {
				linkedResources++
			}
			for k := range kinds {
				byKind[k]++
			}
		}
	}
	t.Logf("documents=%d entries=%d timestamped=%d entries_by_kind=%v fields_by_kind=%v linked=%d linked_with_resource_dates=%d", len(ids), total, withTime, byKind, fields, links, linkedResources)
	t.Logf("published_counts=%d datasets_with_multiple_counts=%d", observedCounts, len(differentCounts))
}

func TestRevisionRecordCounts(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  int
	}{
		{"0", 0}, {"15234", 15234}, {"-1", -1}, {"null", -1}, {"true", -1}, {`"65"`, -1}, {"1.2", -1}, {"3e5", -1}, {"9876543210987654321000", -1},
	} {
		body := `{"total_count":1,"results":[{"dataset_id":"r","records_count":1234,"metas":{"default":{"records_count":` + tc.value + `}}}]}`
		d, err := parseDirectory(source, []byte(body), true)
		if err != nil || len(d.rows) != 1 {
			t.Fatal(tc.value, err)
		}
		n := d.rows[0].Records
		if tc.want < 0 && n != nil || tc.want >= 0 && (n == nil || *n != tc.want) {
			t.Fatal(tc.value, n)
		}
		plain, err := parse(source, []byte(body))
		if err != nil || plain.rows[0].Records != nil || hash(plain.rows) != hash(d.rows) {
			t.Fatal("count leaked to public discovery")
		}
	}
}
