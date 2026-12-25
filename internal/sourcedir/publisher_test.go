package sourcedir

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOrganizationLabels(t *testing.T) {
	for _, tc := range []struct{ doc, label, path string }{
		{`{"success":true,"result":{"count":1,"results":[{"id":"a","organization":{"is_organization":true,"title":"Ajuntament de  Reus"}}]}}`, "Ajuntament de Reus", "organization.title"},
		{`{"success":true,"result":{"count":1,"results":[{"id":"a","organization":{"title":"Transport"},"publisher_name":"City of North"}]}}`, "City of North", "publisher_name"},
		{`{"success":true,"result":{"count":1,"results":[{"id":"a","extras":[{"key":"publisher","value":"Rail authority"}]}]}}`, "Rail authority", "extras.publisher"},
		{`{"total_count":1,"results":[{"dataset_id":"b","metas":{"default":{"publisher":"SNCF Réseau"}}}]}`, "SNCF Réseau", "metas.default.publisher"},
		{`{"resultSetSize":1,"results":[{"resource":{"id":"b","attribution":"Servei Meteorològic de Catalunya"}}]}`, "Servei Meteorològic de Catalunya", "resource.attribution"},
		{`{"dataset":[{"identifier":"r","publisher":{"name":"Regional Authority","@type":"org:Organization"}}]}`, "Regional Authority", "publisher.name"},
		{`{"collections":[{"id":"r","dct:publisher":[{"foaf:name":"Maritime Bureau"}]}]}`, "Maritime Bureau", "dct:publisher[0].foaf:name"},
		{`{"resultSetSize":1,"results":[{"resource":{"id":"b","attribution":"individual","contact_email":"private@example.org"},"owner":{"display_name":"Owner"}}]}`, "", ""},
		{`{"success":true,"result":{"count":1,"results":[{"id":"a","organization":{"title":"Public sector"},"author":"Creator","owner_org":"123"}]}}`, "", ""},
		{`{"success":true,"result":{"count":1,"results":[{"id":"a","organization":{"title":"Global","is_organization":true}}]}}`, "", ""},
		{`{"success":true,"result":{"count":1,"results":[{"id":"a","organization":{"title":"Water Agency","type":"person"}}]}}`, "", ""},
		{`{"success":true,"result":{"count":1,"results":[{"id":"a","extras":[{"key":"publisher","value":"Rail authority"},{"key":"publisher","value":"Rail agency"}]}]}}`, "", ""},
		{`{"openapi":"3.1","info":{"contact":{"name":"Transit Agency"}},"paths":{"/trips":{"get":{}}}}`, "", ""},
	} {
		got, err := parse(source, []byte(tc.doc))
		if err != nil || len(got.rows) != 1 {
			t.Fatalf("parse %s: %v", tc.doc, err)
		}
		r := got.rows[0]
		if r.Publisher != tc.label || r.PublisherField != tc.path {
			t.Errorf("%s: got %q from %q", tc.doc, r.Publisher, r.PublisherField)
		}
		b, err := json.Marshal(r)
		if err != nil || strings.Contains(string(b), "private@") || strings.Contains(string(b), `"publisher":`) != (tc.label != "") {
			t.Errorf("unexpected label in %s", b)
		}
	}
}

func TestAmbiguousOrUnsafePublisher(t *testing.T) {
	for _, v := range []any{nil, 5, []any{"a", "b"}, object{"@type": "foaf:Person", "name": "Regional Agency"},
		object{"is_organization": false, "name": "Water Authority"}, "None", "Unknown", "n/a", "Global", "---", "City Office <private@example.org>", "https://example.org", "www.example.org", "North\nSouth", "Basic\u202econtrol", strings.Repeat("x", 257), "Council via Agency", "Oficina a partir de dades"} {
		label, path := publisher("dcat", object{"publisher": v})
		if label != "" || path != "" {
			t.Errorf("expected no publisher for %v", v)
		}
	}
}

func TestPublisherChangePreservesReceiptAndAccess(t *testing.T) {
	root := t.TempDir()
	original := `{"dataset":[{"identifier":"a","publisher":{"name":"North Council"}}]}`
	previous := importFile(t, root, original, source)
	current := importFile(t, root, strings.Replace(original, "North", "South", 1), source)
	out, err := discover(t.Context(), root, Request{DirectoryID: current, CompareTo: previous})
	if err != nil || out.Changes["changed"] != 1 || *out.AccessChanges != 0 || out.Rows[0].Publisher != "South Council" {
		t.Fatal(out, err)
	}
	rows, _, err := Entries(t.Context(), root, previous)
	if err != nil || rows[0].Publisher != "North Council" || rows[0].PublisherField != "publisher.name" {
		t.Fatal(rows, err)
	}
}

// Set CIVIC_DIRECTORY_STORE to a saved publisher metadata store. Check
// the receipt-backed reader against the original per-record field values.
// Only aggregate counts go into the test log.
func TestPublisherEvidenceReal(t *testing.T) {
	root := os.Getenv("CIVIC_DIRECTORY_STORE")
	if root == "" {
		t.Skip("set CIVIC_DIRECTORY_STORE to verify saved publisher documents")
	}
	ids, err := names(root, folder, "")
	if err != nil || len(ids) == 0 {
		t.Fatal("missing source directories", err)
	}
	for _, id := range ids {
		rows, rec, err := Entries(t.Context(), root, id)
		if err != nil || len(rows) != rec.Entries {
			t.Fatal("receipt mismatch", err)
		}
		b, err := read(filepath.Join(root, folder, id, "source.json"), maxDocument)
		if err != nil {
			t.Fatal(err)
		}
		var doc object
		if err := json.Unmarshal(b, &doc); err != nil {
			t.Fatal(err)
		}
		labels := map[string]string{}
		switch rec.Family {
		case "ckan":
			for _, v := range items(obj(doc["result"])["results"]) {
				m := obj(v)
				labels[field(m, "id")] = field(obj(m["organization"]), "title")
			}
		case "opendatasoft":
			for _, v := range items(doc["results"]) {
				m := obj(v)
				labels[field(m, "dataset_id")] = field(obj(obj(m["metas"])["default"]), "publisher")
			}
		case "socrata":
			for _, v := range items(doc["results"]) {
				m := obj(obj(v)["resource"])
				labels[field(m, "id")] = field(m, "attribution")
			}
		}
		counts := map[string]int{}
		for _, row := range rows {
			if (row.Publisher == "") != (row.PublisherField == "") {
				t.Fatal("partial publisher evidence", id)
			}
			counts[row.PublisherField]++
			switch row.PublisherField {
			case "resource.attribution", "organization.title", "metas.default.publisher":
				if row.Publisher != strings.Join(strings.Fields(labels[row.ID]), " ") {
					t.Fatal("publisher wording mismatch", id)
				}
			}
		}
		t.Log(id, rec.AccessDate, rec.Family, len(rows), counts)
	}
}
