package research

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func fixturePlan(t *testing.T) (string, string, string, Plan) {
	t.Helper()
	root := t.TempDir()
	pin := func(name string, b []byte) Input {
		if err := os.WriteFile(filepath.Join(root, name), b, 0600); err != nil {
			t.Fatal(err)
		}
		return Input{File: name, Bytes: int64(len(b)), SHA: snapshot.Hash(b), AccessDate: "2026-01-01", URL: "https://opendata-ajuntament.barcelona.cat/test", Catalogue: "https://example.invalid/"}
	}
	var districts []map[string]string
	for i := 1; i <= 10; i++ {
		x := 430002 + 10*i
		wkt := fmt.Sprintf("POLYGON ((%d 4580001, %d 4580001, %d 4580020, %d 4580001))", x, x+5, x, x)
		districts = append(districts, map[string]string{"Codi_Districte": fmt.Sprintf("%02d", i), "geometria_etrs89": wkt})
	}
	geo, _ := json.Marshal(districts)
	p := Plan{Schema: Schema, Boundary: pin(boundaryFile, geo), Register: pin(registerFile, []byte("no sensor stream"))}
	for _, name := range []string{"2024-02", "2024-03"} {
		p.Months = append(p.Months, Month{Name: name, Missing: map[string]string{"noise": "absent", "bicing_status": "absent", "bicing_info": "absent"}})
	}
	b, _ := json.Marshal(p)
	pin("test.json", b)
	pin("key", []byte(strings.Repeat("k", 32)))
	return root, filepath.Join(root, "test.json"), filepath.Join(root, "key"), p
}

func TestResearchMissingReproduction(t *testing.T) {
	raw, file, key, _ := fixturePlan(t)
	var id string
	for workers := 1; workers <= 2; workers++ {
		root := t.TempDir()
		idx, e := Index(t.Context(), root, raw, file, workers, nil)
		if e != nil {
			t.Fatal(e)
		}
		d, e := Prepare(t.Context(), root, raw, idx.ID, key, "test", workers, nil)
		if e != nil {
			t.Fatal(e)
		}
		if d.Cells != 1 || d.Hours != 696+743 || d.Months[1].EmptyCellHours != 743 || len(d.Months[1].Bicing.Gaps) != 1 || d.Months[1].Bicing.UnknownReason != "missing_bicing_pair" || workers == 2 && id != d.ID {
			t.Fatal(d)
		}
		id = d.ID
		q := Query{Request: Request{id}, Table: "panel", Month: "2024-03", Limit: 2}
		r, e := Read(t.Context(), root, q)
		if e != nil || len(r.Rows) != 2 || r.Rows[0][2] != "696" || r.Next == nil || *r.Next != 2 || r.Rows[0][10] != "" || r.Rows[0][18] != "" || r.Rows[0][20] != "" {
			t.Fatal(r, e)
		}
		q.Offset = 742
		if r, e := Read(t.Context(), root, q); e != nil || len(r.Rows) != 1 || r.Next != nil {
			t.Fatal(r, e)
		}
		q.Table = "private"
		if _, e := Read(t.Context(), root, q); e == nil {
			t.Fatal("private mapping exposed")
		}
		if _, e := Verify(t.Context(), root, "../../secret"); e == nil {
			t.Fatal("accepted path")
		}
		path := filepath.Join(datasetPath(root, id), tableName(1, "panel"))
		if err := os.Chmod(path, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("damaged"), 0600); err != nil {
			t.Fatal(err)
		}
		q.Table = "panel"
		if _, e := Read(t.Context(), root, q); e == nil {
			t.Fatal("tampered page accepted")
		}
		if _, e := Verify(t.Context(), root, id); e == nil {
			t.Fatal("tampered export accepted")
		}
		if _, e := Prepare(t.Context(), root, raw, idx.ID, key, "test", workers, nil); e == nil {
			t.Fatal("existing damaged destination reused")
		}
	}
}

func TestResearchPlanIntegrity(t *testing.T) {
	raw, file, _, p := fixturePlan(t)
	root := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := Index(ctx, root, raw, file, 2, nil); e == nil {
		t.Fatal("ignored cancellation")
	}
	if _, e := Index(t.Context(), root, raw, file, 5, nil); e == nil {
		t.Fatal("unbounded workers")
	}
	if err := os.WriteFile(filepath.Join(raw, boundaryFile), []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, e := Index(t.Context(), root, raw, file, 1, nil); e == nil {
		t.Fatal("modified polygon accepted")
	}
	p.Months[1].Name = "2024-04"
	if p.validate() == nil {
		t.Fatal("silent gap accepted")
	}
	p.Months = p.Months[:1]
	m := &p.Months[0]
	m.Status = &Input{File: "2024_02_Febrer_BicingNou_ESTACIONS.7z", SHA: p.Register.SHA, Bytes: 50, URL: p.Register.URL, Catalogue: p.Register.Catalogue, AccessDate: p.Register.AccessDate}
	delete(m.Missing, "bicing_status")
	if p.validate() == nil {
		t.Fatal("unpaired Bicing input accepted")
	}
	m.Status = nil
	if p.validate() == nil {
		t.Fatal("unexplained gap accepted")
	}
}
