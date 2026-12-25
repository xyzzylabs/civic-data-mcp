package portalcatalog

import (
	"bytes"
	"compress/gzip"
	"encoding/csv"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
)

func TestMatrixVerificationAndTamper(t *testing.T) {
	ctx, src, dst := t.Context(), t.TempDir(), t.TempDir()
	install := func(e Entry) string {
		r, err := Install(src, Assemble([]Entry{e}))
		if err != nil {
			t.Fatal(err)
		}
		return r.CatalogID
	}
	q := MatrixRequest{CatalogID: install(Entry{Portal: "barcelona", DatasetID: "a", Status: "metadata_only"})}
	if _, err := VerifyCatalog(ctx, src, dst, q); err == nil {
		t.Fatal("implicit point radius")
	}
	q.Radius = 1000
	r, err := VerifyCatalog(ctx, src, dst, q)
	if err != nil || r.VerifiedPages != 0 || r.Datasets != 1 || r.Checks != 0 {
		t.Fatal(r, err)
	}
	if _, err = VerifyCatalog(ctx, src, dst, q); err == nil {
		t.Fatal("overwriting a matrix")
	}
	r2, err := VerifyCatalog(ctx, src, t.TempDir(), q)
	if err != nil || r2.MatrixID != r.MatrixID {
		t.Fatal("unstable receipt", err)
	}
	query := MatrixQuery{MatrixID: r.MatrixID}
	p, err := ReadMatrix(ctx, dst, query)
	if err != nil || p.Total != 0 || p.SHA256 == "" || p.Summary.MatrixID != r.MatrixID {
		t.Fatal(p, err)
	}
	for _, name := range []string{"sources.json", "pairs.csv.gz", "receipt.json"} {
		path := filepath.Join(dst, matrixFolder, r.MatrixID, name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, append(data, ' '), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = ReadMatrix(ctx, dst, query); err == nil {
			t.Fatal("accepted altered", name)
		}
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	a := compatEntry(t, "missing", portaljoin.Row{"year": 2024})
	a.Modes = Modes(a, a)
	q.CatalogID = install(a)
	if _, err = VerifyCatalog(ctx, src, dst, q); err == nil {
		t.Fatal("missing capture")
	}
	entries, err := os.ReadDir(filepath.Join(dst, matrixFolder))
	if err != nil || len(entries) != 1 {
		t.Fatal("leaked pending matrix", entries, err)
	}
}

func TestMatrixPageReplayPredicates(t *testing.T) {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	w := csv.NewWriter(gz)
	err := w.WriteAll([][]string{
		matrixHeader,
		{"0", "1", "space_time", "day", "radius", "matched", "2", "true", "false", "1", "2", "1", "2", "one_to_many"},
		{"0", "2", "municipality_time", "year", "", "no_overlap", "0", "false", "false", "1", "2", "0", "0", "none"},
		{"1", "2", "time", "hour", "", "needs_review", "", "", "", "", "", "", "", ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = gz.Close(); err != nil {
		t.Fatal(err)
	}
	src := []MatrixSource{{Capture: strings.Repeat("a", 64)}, {Capture: strings.Repeat("b", 64)}, {Capture: strings.Repeat("c", 64)}}
	read := func(q MatrixQuery) MatrixPage {
		p := MatrixPage{Summary: MatrixSummary{Checks: 3, Request: MatrixRequest{Radius: 900}}, Query: q}
		if err := p.scan(t.Context(), b.Bytes(), src); err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := read(MatrixQuery{Limit: 1, Status: "all", CaptureID: src[1].Capture})
	h := p.Checks[0]
	if p.Total != 2 || *p.NextOffset != 1 || h.Join.PairRadiusM != 900 || h.Join.Grain != "day" || h.Join.Right.CaptureIDs[0] != src[1].Capture || !*h.Partial || *h.TotalPairs != 2 {
		t.Fatal(p)
	}
	p = read(MatrixQuery{Limit: 2, Status: "all", CompleteOnly: true})
	if p.Total != 1 || !p.Checks[0].Join.SameMunicipality || *p.Checks[0].TotalPairs != 0 {
		t.Fatal(p)
	}
	p = read(MatrixQuery{Status: "all", Offset: 2, Limit: 1})
	if p.Total != 3 || p.NextOffset != nil || p.Checks[0].Join != nil || p.Checks[0].TotalPairs != nil {
		t.Fatal(p)
	}
}
