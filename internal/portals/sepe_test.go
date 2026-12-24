package portals

import (
	"context"
	"strings"
	"testing"
)

const sepeTestCSV = ";;;;PARO\nCódigo mes ;mes;Código de CA;Comunidad Autónoma;Codigo Provincia;Provincia;Codigo Municipio; Municipio;total Paro Registrado;Agricultura\n" +
	"202504;Abril;9;Cataluña;8;Barcelona;08019;Barcelona;56;<5\n" +
	"202504;Abril;9;Cataluña;8;Barcelona;08020;Begues;21;9\n" +
	"202505;Mayo;9;Cataluña;8;Barcelona;08019;Barcelona;18;8\n"

func TestSEPESelectionAndSafety(t *testing.T) {
	fetch := func(_ context.Context, u string) ([]byte, error) {
		if u != sepeFile("Paro") {
			t.Fatal(u)
		}
		var b []byte
		for _, c := range sepeTestCSV {
			b = append(b, byte(c))
		}
		return b, nil
	}
	q := Request{Portal: "sepe", DatasetID: "paro", Filters: map[string]string{"municipality_code": "08019"}, Limit: 1, Columns: []string{"month", "Agricultura", "region"}}
	got, err := sepe(t.Context(), "query", q, fetch)
	if err != nil || *got.Total != 2 || !got.More || len(got.Rows) != 1 || got.Rows[0]["Agricultura"] != "<5" || got.Rows[0]["month"] != "2025-04" || got.Rows[0]["region"] != "Cataluña" || len(got.Rows[0]) != 3 {
		t.Fatal(got, err)
	}
	q.Offset = 1
	got, err = sepe(t.Context(), "query", q, fetch)
	if err != nil || got.More || got.Rows[0]["month"] != "2025-05" {
		t.Fatal(got, err)
	}
	q.Offset = 0
	q.Filters["municipality_code"] = "8019"
	got, err = sepe(t.Context(), "query", q, fetch)
	if err != nil || *got.Total != 0 {
		t.Fatal(got, err)
	}
	q.Filters["unknown"] = "1"
	if _, err := sepe(t.Context(), "query", q, fetch); err == nil {
		t.Fatal("unknown field")
	}
	if responseLimit(sepeFile("Paro")) != 12<<20 || responseLimit(sepeFile("Paro")+"?x") != maxResponse || responseLimit(sepeFile("invented")) != maxResponse {
		t.Fatal("expanded unrelated budget")
	}
	if _, err := sepe(t.Context(), "query", Request{DatasetID: "not-allowed"}, nil); err == nil {
		t.Fatal("unknown series")
	}
	for _, bad := range []string{"<html/>", sepeTestCSV + "truncated", strings.ReplaceAll(sepeTestCSV, "202505", "202513"), strings.ReplaceAll(sepeTestCSV, "total Paro Registrado", "Total Contratos"), strings.ReplaceAll(sepeTestCSV, "08019", "8019")} {
		if _, err := sepePage(t.Context(), "query", Request{Limit: 1}, Dataset{}, "total Paro Registrado", []byte(bad)); err == nil {
			t.Fatal("accepted malformed data")
		}
	}
}
func TestCuratedSearchCannotBypassQueryEvidence(t *testing.T) {
	for _, p := range []string{"miteco", "ine", "ree", "sepe"} {
		seeds := CuratedSeeds(p)
		if len(seeds) == 0 {
			t.Fatal(p)
		}
		got, in, err := execute(t.Context(), "search", Request{Portal: p}, nil)
		if err != nil || *got.Total != len(seeds) || len(in) != 0 {
			t.Fatal(p, err)
		}
		if _, _, err := execute(t.Context(), "query", seeds[0].Options[0], func(context.Context, string) (payload, error) { return payload{}, fail("offline", "test") }); err == nil {
			t.Fatal("query without a response")
		}
	}
}
