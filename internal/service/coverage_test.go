package service

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/noise"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
)

func code(t *testing.T, err error, want string) {
	t.Helper()
	var e *snapshot.Error
	if !errors.As(err, &e) || e.Code != want {
		t.Fatalf("expected %s, got %v", want, err)
	}
}

func prepare(t *testing.T, root, rows string) Request {
	t.Helper()
	dir := t.TempDir()
	if err := fixture.Write(dir, rows); err != nil {
		t.Fatal(err)
	}
	s, err := snapshot.Import(root, filepath.Join(dir, "inputs.json"), filepath.Join(dir, fixture.Stem+".zip"), "2026-01", noise.Profile)
	if err != nil {
		t.Fatal(err)
	}
	return Request{s.ID, "2026-01-02T00:00:00+01:00", "2026-01-02T02:00:00+01:00", noise.Zone, "hour"}
}

func TestWindowAndIdentity(t *testing.T) {
	root := t.TempDir()
	lines := strings.Split(strings.TrimSpace(fixture.Rows), "\n")
	slices.Reverse(lines)
	seen := map[string]bool{}
	for _, tc := range []struct {
		rows         string
		count, cells int
	}{
		{fixture.Rows, 4, 3},
		{strings.Join(lines, "\n") + "\n", 4, 3},
		{strings.ReplaceAll(fixture.Rows, ",41", ",31"), 4, 3},
		{fixture.Rows + "2026-01-02T00:00:03Z,2026-01-02T01:00:03+01:00,A,12\n", 5, 4},
	} {
		q := prepare(t, root, tc.rows)
		v, err := GetCoverage(root, q)
		if err != nil {
			t.Fatal(err)
		}
		if v.Rows != tc.count || v.ReportingIDs != 2 || v.OccupiedHours != 2 || v.Hours != 2 || v.OccupiedIDHours != tc.cells || v.PossibleIDHours != 4 || v.Excluded != (Exclusions{OutsideWindow: 1}) {
			t.Fatalf("unexpected result %+v", v)
		}
		if seen[v.EvidenceID] {
			t.Fatal("different bytes reused evidence")
		}
		seen[v.EvidenceID] = true
		if prepare(t, root, tc.rows) != q {
			t.Fatal("snapshot identity unstable")
		}
		r, err := GetEvidence(root, Lookup{v.EvidenceID})
		if err != nil || r.Result == nil || !reflect.DeepEqual(*r.Result, v) {
			t.Fatalf("receipt mismatch %v", err)
		}
		v.EvidenceID = ""
		b, _ := json.Marshal(v)
		if snapshot.Hash(b) != r.ResultSHA256 {
			t.Fatal("result digest mismatch")
		}
		_, err = GetEvidence(root, Lookup{strings.Replace(r.EvidenceID, ".24.26.", ".24.27.", 1)})
		code(t, err, "evidence_unavailable")
	}
}

func TestEmptyAndErrors(t *testing.T) {
	root := t.TempDir()
	q := prepare(t, root, fixture.Rows)
	q.Start = "2026-01-03T00:00:00+01:00"
	q.End = "2026-01-03T01:00:00+01:00"
	v, err := GetCoverage(root, q)
	if err != nil || v.Rows != 0 || v.ReportingIDs != 0 || v.PossibleIDHours != 0 || v.Excluded.OutsideWindow != 5 || len(v.Warnings) == 0 {
		t.Fatal(v, err)
	}
	for _, s := range []string{"2026-01-03T00:30:00+01:00", "2026-01-03T00:00:00+02:00", q.End, "garbage"} {
		x := q
		x.Start = s
		_, err = GetCoverage(root, x)
		code(t, err, "invalid_request")
	}
	for _, raw := range []string{"{}", `{"evidence_id":42}`, `{"evidence_id":"x","mode":"explore"}`, `{"evidence_id":"x"}{}`} {
		_, err := Tools[1].Run(root, []byte(raw))
		code(t, err, "invalid_request")
	}
	_, err = Tools[1].Run(root, make([]byte, MaxRequest+1))
	code(t, err, "budget_exceeded")
	_, err = GetEvidence(root, Lookup{"../archive.zip"})
	code(t, err, "evidence_unavailable")
}

func TestReplayChecksEveryFile(t *testing.T) {
	for _, name := range []string{"manifest.json", "archive.zip", "hours.json"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			q := prepare(t, root, fixture.Rows)
			v, err := GetCoverage(root, q)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, q.SnapshotID, name)
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			b[len(b)/2] ^= 1
			if err = os.Chmod(path, 0600); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(path, b, 0600); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"digest_mismatch", "missing_file"} {
				_, err = GetEvidence(root, Lookup{v.EvidenceID})
				code(t, err, want)
				_, err = GetCoverage(root, q)
				code(t, err, want)
				if want == "digest_mismatch" {
					if err = os.Remove(path); err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}

func TestPublishedSchemas(t *testing.T) {
	b, err := os.ReadFile("../../schemas/v1.json")
	if err != nil {
		t.Fatal(err)
	}
	generated, err := json.Marshal(Tools)
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	if json.Unmarshal(b, &got) != nil || json.Unmarshal(generated, &want) != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("regenerate schemas/v1.json with civic schemas")
	}
	root := t.TempDir()
	q := prepare(t, root, fixture.Rows)
	v, err := GetCoverage(root, q)
	if err != nil {
		t.Fatal(err)
	}
	road := prepareRoad(t, root)
	for name, input := range map[string]any{"get_coverage": q, "get_evidence": Lookup{v.EvidenceID}, "describe_dataset": DatasetRequest{road}, "query_data": DataRequest{SnapshotID: road}} {
		i := slices.IndexFunc(Tools, func(tool Tool) bool { return tool.Name == name })
		if i < 0 {
			t.Fatal(name)
		}
		raw, _ := json.Marshal(input)
		value, err := Tools[i].Run(root, raw)
		if err != nil {
			t.Fatal(err)
		}
		encoded, _ := json.Marshal(value)
		var object any
		if err = json.Unmarshal(encoded, &object); err != nil {
			t.Fatal(err)
		}
		resolved, err := Tools[i].Output.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = resolved.Validate(object); err != nil {
			t.Fatal(err)
		}
	}
}
