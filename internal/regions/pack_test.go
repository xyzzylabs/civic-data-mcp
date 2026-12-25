package regions

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestOperatorSelection(t *testing.T) {
	empty, err := DecodeAll(nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("zero inputs must leave the registry empty: %v, %v", empty, err)
	}
	vic, err := os.ReadFile("../packs/catalonia/vic.json")
	if err != nil {
		t.Fatal(err)
	}
	other, err := os.ReadFile("../../examples/xema-points.json")
	if err != nil {
		t.Fatal(err)
	}
	lib, err := DecodeAll([][]byte{vic, other})
	if err != nil || len(lib) != 2 || lib[0].City != "vic" || lib[0].Code != "08298" || lib[1].Name != "" || lib[1].Code != "" {
		t.Fatalf("selection changed operator order or filled in missing metadata: %v", err)
	}
	if s, ok := lib[0].Find("vic-schools-2024"); !ok || s.Profile.City != "vic" {
		t.Fatal("profile is missing the selected city")
	}
	change := func(from, to string) []byte {
		return bytes.Replace(other, []byte(from), []byte(to), 1)
	}
	for name, extra := range map[string][]byte{
		"duplicate city":              vic,
		"duplicate source key":        change(`"key": "xema-points"`, `"key": "vic-schools-2024"`),
		"duplicate municipality code": change(`"version":`, `"municipality_code":"08298","version":`),
		"invalid municipality code":   change(`"version":`, `"municipality_code":"08XX8","version":`),
		"null municipality code":      change(`"version":`, `"municipality_code":null,"version":`),
		"empty municipality code":     change(`"version":`, `"municipality_code":"","version":`),
		"short municipality code":     change(`"version":`, `"municipality_code":"8298","version":`),
		"invalid name":                change(`"version":`, `"name":"test\ncity","version":`),
		"duplicate field":             change(`"version":`, `"city":"other","version":`),
		"unknown field":               change(`"version":`, `"custom":"x","version":`),
		"trailing value":              append(bytes.Clone(other), '0'),
		"too large":                   append(bytes.Clone(other), bytes.Repeat([]byte{' '}, 2<<20)...),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := DecodeAll([][]byte{vic, extra})
			var failure *snapshot.Error
			if got != nil || !errors.As(err, &failure) || failure.Code != "invalid_pack" {
				t.Fatalf("expected atomic rejection, got %d packs, %v", len(got), err)
			}
		})
	}
}

func TestCatalogValidation(t *testing.T) {
	raw, err := os.ReadFile("../../examples/xema-points.json")
	if err != nil {
		t.Fatal(err)
	}
	const meta = `{"dataset_id":"demo","original_name":"example","original_title":"Sample","publisher":"Example","metadata_url":"https://example.org/d?id=demo","access_date":"2025-01-01","aliases":{"en":["sample"]}}`
	attach := func(base []byte, entry string) []byte {
		return bytes.Replace(base, []byte(`"version":`), []byte(`"catalog":[`+entry+`],"version":`), 1)
	}
	p, err := Decode(bytes.NewReader(attach(raw, meta)))
	if err != nil || len(p.Catalog) != 1 || p.Catalog[0].ID != "demo" {
		t.Fatal("valid catalog rejected", err)
	}
	vic, err := os.ReadFile("../packs/catalonia/vic.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{
		attach(vic, meta),
		attach(raw, meta+","+meta),
		bytes.Replace(attach(raw, meta), []byte("?id=demo"), []byte("?token=demo"), 1),
		bytes.Replace(attach(raw, meta), []byte(`"en"`), []byte(`"unknown"`), 1),
		bytes.Replace(attach(raw, meta), []byte(`"dataset_id"`), []byte(`"override":true,"dataset_id"`), 1),
	} {
		if _, err := Decode(bytes.NewReader(bad)); err == nil {
			t.Fatal("unreviewable catalog accepted")
		}
	}
}
