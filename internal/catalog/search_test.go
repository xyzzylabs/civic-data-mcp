package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestMain(m *testing.M) {
	var p struct {
		Catalog []Dataset `json:"catalog"`
	}
	raw, err := os.ReadFile("../packs/barcelona.json")
	if err != nil {
		panic(err)
	}
	if err = json.Unmarshal(raw, &p); err != nil {
		panic(err)
	}
	if err = Install(p.Catalog, nil); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func search(t *testing.T, root string, q Request) Result {
	t.Helper()
	got, err := Search(root, q)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestAliases(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct{ id, en, es, ca string }{
		{EquipmentID, "noise sensor locations", "ubicaciones de sonómetros", "ubicacions de sonòmetres"},
		{DailyID, "daily weather", "meteorología diaria", "meteorologia diària"},
		{WeatherID, "xema", "XEMA", "Xema"},
		{PortID, "port weather", "meteorología del puerto", "meteorologia del port"},
		{NoiseID, "noise", "ruido", "soroll"},
		{NoiseID, "BARCELONA environmental noise", "contaminacion acustica", "contaminació ACÚSTICA"},
		{BicingStatusID, "bike availability", "disponibilidad de bicicletas", "disponibilitat de bicicletes"},
		{BicingInfoID, "station locations", "ubicación de estaciones", "ubicacio de les estacions"},
		{BicingInfoID, "station metadata", "informacio\u0301n de las estaciones", "historial d’ubicacions"},
	} {
		for lang, query := range map[string]string{"en": tc.en, "es": tc.es, "ca": tc.ca} {
			v := search(t, root, Request{Language: lang, Query: query})
			if v.Total != 1 || v.Ambiguous || len(v.Matches) != 1 {
				t.Fatalf("%q: %+v", query, v)
			}
			m := v.Matches[0]
			if m.DatasetID != tc.id || m.MatchReason != "alias" || m.MatchedAlias == "" || m.OriginalTitle == "" || m.OriginalName == "" || !strings.Contains(m.MetadataURL, tc.id) || m.MetadataAccessDate == "" || m.EditionCount != 0 || len(m.Editions) != 0 {
				t.Fatalf("%q: %+v", query, m)
			}
		}
	}
	for _, d := range configured() {
		for query, reason := range map[string]string{d.ID: "dataset_id", d.Name: "original_name", d.Title: "original_title"} {
			publisher := d.Publisher
			switch publisher {
			case "Ajuntament de Barcelona":
				publisher = "Open Data BCN"
			case PortPublisher:
				publisher = "Port de Barcelona"
			case "Servei Meteorològic de Catalunya":
				publisher = "Meteocat"
			}
			if query == d.ID {
				reason = "dataset_id"
			}
			v := search(t, root, Request{Language: "ca", Query: query, Publisher: publisher})
			if len(v.Matches) != 1 || v.Matches[0].DatasetID != d.ID || v.Matches[0].MatchReason != reason {
				t.Fatalf("%q: %+v", query, v)
			}
		}
	}
}

func TestAmbiguityAndFilters(t *testing.T) {
	root := t.TempDir()
	for _, lang := range []string{"en", "es", "ca"} {
		q := Request{Query: "Bicing", Language: lang, Publisher: "Ajuntament de Barcelona", Limit: 1}
		first := search(t, root, q)
		if !first.Ambiguous || first.Total != 2 || len(first.Matches) != 1 || first.NextCursor == "" {
			t.Fatal(first)
		}
		q.Cursor = first.NextCursor
		second := search(t, root, q)
		if !second.Ambiguous || len(second.Matches) != 1 || first.Matches[0].DatasetID == second.Matches[0].DatasetID || second.NextCursor != "" {
			t.Fatal(second)
		}
	}
	for _, q := range []Request{
		{Query: "noise", Language: "es"},
		{Query: "weather", Language: "ca"},
		{Query: "bicing", Language: "es", Publisher: "another publisher"},
		{Query: "noise", Language: "en", Month: "2025-04"},
	} {
		v := search(t, root, q)
		if v.Total != 0 || v.Matches == nil || v.NextCursor != "" || v.Ambiguous {
			t.Fatal(v)
		}
	}
}

// These are mock manifests and empty backing files, never publisher bytes.
// Discovery must not read the archive as measurements.
func manifest(t *testing.T, root, month, distribution string, synthetic bool) string {
	t.Helper()
	m := snapshot.Manifest{
		DatasetID: BicingStatusID, Publisher: publisher, DeclaredMonth: month, DistributionID: distribution,
		AccessDate: "2026-03-01", Input: snapshot.Pin{URL: "https://example.org/" + distribution, Synthetic: synthetic},
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	id := snapshot.Hash(b)
	dir := filepath.Join(root, id)
	if err = os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for f, data := range map[string][]byte{"manifest.json": b, "archive.7z": nil, "index.json": nil} {
		if err = os.WriteFile(filepath.Join(dir, f), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func TestPeriodBeforePagination(t *testing.T) {
	root := t.TempDir()
	target := manifest(t, root, "2025-04", "target", false)
	manifest(t, root, "2025-04", "fixture", true)
	for i := 1; i <= 12; i++ {
		manifest(t, root, fmt.Sprintf("2026-%02d", i), fmt.Sprint(i), false)
	}
	q := Request{Query: "bicycle availability", Language: "en"}
	first := search(t, root, q)
	if first.Matches[0].EditionCount != 13 || len(first.Matches[0].Editions) != 10 || first.NextCursor == "" {
		t.Fatal(first)
	}
	q.Cursor = first.NextCursor
	last := search(t, root, q)
	got := last.Matches[0].Editions
	if len(got) != 3 || got[2].SnapshotID != target || last.NextCursor != "" {
		t.Fatal(last)
	}
	q.Month = "2025-04"
	if _, err := Search(root, q); err == nil {
		t.Fatal("cursor accepted after query changed")
	}
	q.Cursor = ""
	m := search(t, root, q).Matches[0]
	if m.EditionCount != 1 || m.Editions[0].SnapshotID != target || m.Editions[0].DistributionID != "target" || m.Editions[0].URL != "https://example.org/target" {
		t.Fatal(m)
	}
	q.Month = "2024-04"
	if search(t, root, q).Total != 0 {
		t.Fatal("wrong-year substitution")
	}
	manifest(t, root, "2025-04", "revision", false)
	q.Month = "2025-04"
	if search(t, root, q).Matches[0].EditionCount != 2 {
		t.Fatal("lost alternate edition")
	}
	q.Month, q.Cursor = "", first.NextCursor
	if _, err := Search(root, q); err == nil {
		t.Fatal("stale cursor accepted")
	}
	if err := os.Remove(filepath.Join(root, target, "archive.7z")); err != nil {
		t.Fatal(err)
	}
	q.Cursor = ""
	var e *snapshot.Error
	if _, err := Search(root, q); !errors.As(err, &e) || e.Code != "missing_file" {
		t.Fatalf("missing archive: %v", err)
	}
}

func TestInvalidRequests(t *testing.T) {
	root := t.TempDir()
	for _, q := range []Request{
		{Query: "noise", Language: "fr"},
		{Query: "  ", Language: "en"},
		{Query: "noise", Language: "en", Month: "2025-13"},
		{Query: "noise", Language: "en", Limit: 21},
		{Query: "noise", Language: "en", Cursor: "../x"},
	} {
		var e *snapshot.Error
		if _, err := Search(root, q); !errors.As(err, &e) || e.Code != "invalid_request" {
			t.Fatalf("%+v: %v", q, err)
		}
	}
}

func TestWeatherSources(t *testing.T) {
	root := t.TempDir()
	for lang, q := range map[string]string{"en": "precipitation", "ca": "pluja", "es": "precipitación"} {
		both := search(t, root, Request{Language: lang, Query: q})
		if !both.Ambiguous || both.Total != 2 {
			t.Fatal(both)
		}
		for name, want := range map[string]string{PortPublisher: PortID, "Meteocat": WeatherID} {
			v := search(t, root, Request{Language: lang, Query: q, Publisher: name})
			if v.Total != 1 || v.Matches[0].DatasetID != want {
				t.Fatal(v)
			}
		}
	}
}

func TestRegisteredSources(t *testing.T) {
	// Each row represents a distinct dataset or direct feed. Annual editions
	// and supplementary catalogue responses share the same dataset ID.
	if len(configured()) != 38 || PublisherFor("unregistered") != "" {
		t.Fatal("unexpected catalogue size or default publisher")
	}
	root := t.TempDir()
	seen := map[string]bool{}
	for _, d := range configured() {
		if seen[d.ID] || d.ID == "" || d.Title == "" || d.Name == "" || PublisherFor(d.ID) == "" || !strings.HasPrefix(d.URL, "https://") || strings.Contains(d.URL, "{id}") {
			t.Fatalf("invalid catalogue identity: %v", d)
		}
		seen[d.ID] = true
		for _, lang := range []string{"en", "es", "ca", "ru"} {
			names := d.Aliases[lang]
			if len(names) == 0 {
				t.Fatalf("missing %s aliases for %s", lang, d.ID)
			}

			unique := false
			for _, name := range names {
				v := search(t, root, Request{Language: lang, Query: name})
				ok := false
				for _, m := range v.Matches {
					if m.DatasetID == d.ID && m.Publisher == PublisherFor(d.ID) {
						ok = true
					}
				}
				if !ok {
					t.Fatalf("%s alias %q should find %s", lang, name, d.ID)
				}
				unique = unique || v.Total == 1
			}
			if !unique {
				t.Fatalf("missing unambiguous %s alias for %s", lang, d.ID)
			}
			v := search(t, root, Request{Language: lang, Query: d.ID})
			if v.Total != 1 || v.Matches[0].DatasetID != d.ID || v.Matches[0].MatchReason != "dataset_id" {
				t.Fatalf("wrong ID for %s: %+v", d.ID, v)
			}
		}
	}

}

func TestSourceDisambiguation(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		lang, term, filter string
		want               []string
	}{
		{"es", "trafico", "Open Data BCN", []string{roadStateID, travelTimeID}},
		{"ca", "Qualitat de l’aire", "", []string{airID, catalanAirID}},
		{"en", "air quality", "Generalitat de Catalunya", []string{catalanAirID}},
		{"es", "agenda cultural", "Agenda Cultural", []string{regionalCultureID}},
		{"en", "public holidays", "", []string{holidaysID, regionalHolidaysID, localHolidaysID}},
		{"ca", "tràfic portuari", "Port de Barcelona", []string{passengersID, vesselsID}},
		{"en", "football results", "FixtureDownload", []string{FixturesID}},
		{"en", "football results", "Open Data BCN", nil},
		{"es", "recintos de conciertos", "EICUB", []string{ConcertsID}},
		{"ca", "dades d’aforament", "Port de Barcelona", nil},
	} {
		v := search(t, root, Request{Query: tc.term, Language: tc.lang, Publisher: tc.filter})
		if v.Total != len(tc.want) || v.Ambiguous != (len(tc.want) > 1) {
			t.Fatalf("unexpected matches for %+v: %+v", tc, v)
		}
		for j, id := range tc.want {
			if v.Matches[j].DatasetID != id {
				t.Fatal(v)
			}
		}
	}
}

func TestMetadataAndMonthlyEditions(t *testing.T) {
	src := snapshot.Manifest{Publisher: publisher, DatasetID: roadStateID, Parser: "native-ckan/v1", Transform: "source-table/v1"}
	data := src
	data.DeclaredMonth = "2024-04"
	data.Parser = "native-traffic/v1"
	wrong := data
	wrong.Publisher = PortPublisher
	fixture := data
	fixture.Input.Synthetic = true
	local := []snapshot.Snapshot{
		{ID: "metadata", Source: src}, {ID: "traffic", Source: data},
		{ID: "wrong-publisher", Source: wrong}, {ID: "fixture", Source: fixture},
	}
	q := Request{Query: "road states", Language: "en"}
	found := matches(q.Query, "", q, local)
	if len(found) != 1 || found[0].EditionCount != 2 || found[0].Editions[0].Parser != data.Parser || found[0].Editions[1].Parser != src.Parser {
		t.Fatalf("expected separate monthly and metadata editions: %+v", found)
	}
	q.Month = "2024-04"
	found = matches(q.Query, "", q, local)
	if len(found) != 1 || found[0].EditionCount != 1 || found[0].Editions[0].SnapshotID != "traffic" {
		t.Fatal(found)
	}
}
