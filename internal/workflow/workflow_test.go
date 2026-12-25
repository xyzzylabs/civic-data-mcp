package workflow

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

type question struct {
	Question string `json:"question"`
}
type proposed struct {
	ID        string   `json:"plan_id,omitempty"`
	Status    string   `json:"status"`
	Tool      string   `json:"tool,omitempty"`
	Arguments record   `json:"arguments,omitempty"`
	Sources   []record `json:"sources,omitempty"`
	Issues    []record `json:"issues,omitempty"`
}

func TestReviewAndExecution(t *testing.T) {
	id := strings.Repeat("a", 64)
	calls := 0
	p := proposed{Status: "ready", ID: id, Tool: "join_sources", Arguments: record{"question": "planned"}, Sources: []record{{"dataset_id": "b[evil](url)<i>", "snapshot_id": id}}}
	planner := module.ToolOf("plan_query", "plan", func(_ context.Context, root string, q question) (proposed, error) {
		if q.Question != "original" || root != "local" {
			t.Fatal("unexpected planner request")
		}
		return p, nil
	})
	reader := module.ToolOf("join_sources", "join", func(_ context.Context, root string, q question) (record, error) {
		if q.Question != "planned" || root != "local" {
			t.Fatal("unreviewed arguments")
		}
		calls++
		return record{"buckets": 24, "joint_buckets": 0, "evidence_id": id, "rules": []string{"one < two"}}, nil
	})
	if len(Tools([]module.Tool{reader})) != 0 {
		t.Fatal("registered without planner")
	}
	tools := Tools([]module.Tool{reader, planner})
	if len(tools) != 2 {
		t.Fatal("missing workflow tools")
	}
	run := func(i int, req string, code string) Outcome {
		t.Helper()
		value, err := tools[i].Run("local", []byte(req))
		if code != "" {
			if e, ok := err.(*snapshot.Error); !ok || e.Code != code {
				t.Fatalf("expected %s, got %v", code, err)
			}
			return Outcome{}
		}
		if err != nil {
			t.Fatal(err)
		}
		return value.(Outcome)
	}
	q := `{"question":"original"}`
	req := `{"request":` + q + `,"plan_id":"` + id + `"}`
	answer := run(1, q, "")
	reviewed := run(0, req, "")
	raw, _ := json.Marshal(answer.Result)
	if reviewed.ResultSHA256 != snapshot.Hash(raw) || answer.ResultSHA256 != reviewed.ResultSHA256 || answer.EvidenceID != id || !strings.Contains(answer.Answer, "0 of 24") || strings.Contains(answer.Markdown, "[evil]") || strings.Contains(answer.Markdown, "<") || len(answer.Warnings) != 1 || reviewed.Answer != "" {
		t.Fatal("unsafe or inaccurate summary")
	}
	run(0, strings.Replace(req, "original\"", `original","tool":"other"`, 1), "invalid_request")
	run(0, strings.Replace(req, id, "", 1), "invalid_request")
	run(0, strings.Replace(req, id, strings.Repeat("b", 64), 1), "plan_changed")
	run(1, `{"question":"original","question":"override"}`, "invalid_request")
	p.Tool = "other"
	run(1, q, "invalid_plan")
	p.Tool = "join_sources"
	p.Arguments = nil
	run(1, q, "invalid_plan")
	p = proposed{Status: "blocked", Issues: []record{{"message": "Select an edition."}}}
	run(0, req, "plan_changed")
	if got := run(1, q, ""); got.Status != "blocked" || got.Result != nil || !strings.Contains(got.Answer, "edition") {
		t.Fatal("missing block explanation")
	}
	if calls != 2 {
		t.Fatalf("unexpected reader calls %d", calls)
	}
}
