package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
	"github.com/xyzzylabs/civic-data-mcp/internal/workflow"
)

func TestReviewedExecutionRechecksEditionsAndBytes(t *testing.T) {
	root := t.TempDir()
	first := prepare(t, root, fixture.Rows).SnapshotID
	tools, err := Profile("", false, "", "geo")
	if err != nil {
		t.Fatal(err)
	}
	plan := profileTool(t, tools, "plan_query")
	execute := profileTool(t, tools, "execute_plan")
	answer := profileTool(t, tools, "answer_query")
	q := PlanRequest{Datasets: []string{"synthetic-noise"}, Month: "2026-01"}
	review := func() ([]byte, []byte) {
		t.Helper()
		raw, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		result, err := plan.Run(root, raw)
		if err != nil {
			t.Fatal(err)
		}
		p := result.(PlanResult)
		if len(p.PlanID) != 64 || p.Status != "ready" {
			t.Fatalf("expected a ready plan, got %+v", p)
		}
		req, err := json.Marshal(map[string]any{"request": q, "plan_id": p.PlanID})
		if err != nil {
			t.Fatal(err)
		}
		return raw, req
	}
	raw, req := review()
	result, err := execute.Run(root, req)
	if err != nil || result.(workflow.Outcome).Status != "completed" {
		t.Fatal("valid execution", err)
	}
	core, err := Profile("", false, "", "core")
	if err != nil {
		t.Fatal(err)
	}
	denied, err := profileTool(t, core, "answer_query").Run(root, raw)
	if err != nil || denied.(workflow.Outcome).Status != "blocked" {
		t.Fatal("disabled tool executed", err)
	}
	prepare(t, root, strings.ReplaceAll(fixture.Rows, ",41", ",31"))
	_, err = execute.Run(root, req)
	code(t, err, "plan_changed")
	blocked, err := answer.Run(root, raw)
	if err != nil || blocked.(workflow.Outcome).Status != "blocked" {
		t.Fatal("ambiguous edition", err)
	}
	q.SnapshotIDs = []string{first}
	raw, req = review()
	path := filepath.Join(root, first, "archive.zip")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)/2] ^= 1
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = execute.Run(root, req)
	code(t, err, "digest_mismatch")
	_, err = answer.Run(root, raw)
	code(t, err, "digest_mismatch")
}
