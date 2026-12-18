package service

import (
	"encoding/json"

	"github.com/google/jsonschema-go/jsonschema"
)

const MaxRequest = 4096

type Tool struct {
	Name        string                            `json:"name"`
	Description string                            `json:"description"`
	Input       *jsonschema.Schema                `json:"inputSchema"`
	Output      *jsonschema.Schema                `json:"outputSchema"`
	Run         func(string, []byte) (any, error) `json:"-"`
}

func schema[T any]() *jsonschema.Schema {
	s, err := jsonschema.For[T](nil)
	if err != nil {
		panic(err)
	}
	return s
}

func tool[In, Out any](name, desc string, run func(string, In) (Out, error)) Tool {
	in, out := schema[In](), schema[Out]()
	limit := 160
	for _, p := range in.Properties {
		p.MaxLength = &limit
	}
	if p := in.Properties["grain"]; p != nil {
		p.Enum = []any{"hour"}
		in.Properties["snapshot_id"].Pattern = "^[0-9a-f]{64}$"
	}
	resolved, err := in.Resolve(nil)
	if err != nil {
		panic(err)
	}
	return Tool{name, desc, in, out, func(root string, b []byte) (any, error) {
		if len(b) > MaxRequest {
			return nil, fail("budget_exceeded", "request exceeds 4096 bytes")
		}
		var raw any
		var q In
		if json.Unmarshal(b, &raw) != nil || resolved.Validate(raw) != nil || json.Unmarshal(b, &q) != nil {
			return nil, fail("invalid_request", "expected arguments matching the "+name+" input schema")
		}
		return run(root, q)
	}}
}

var Tools = []Tool{
	tool("get_coverage", "Count reporting installations and occupied hours within one verified snapshot. Use whole hours in the source timezone.", GetCoverage),
	tool("get_evidence", "Verify and reconstruct a coverage receipt from its evidence ID, including source, exclusions and processing versions.", GetEvidence),
}
