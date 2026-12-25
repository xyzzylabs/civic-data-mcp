// Package module defines the offline provider protocol and shared tool descriptors.
// Module implementations need no knowledge of the MCP transport.
package module

import (
	"context"
	"encoding/json"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const MaxRequest = 4096
const Protocol = "civic-module/v1"

type Tool struct {
	Name        string                                             `json:"name"`
	Description string                                             `json:"description"`
	Input       *jsonschema.Schema                                 `json:"inputSchema"`
	Output      *jsonschema.Schema                                 `json:"outputSchema"`
	Run         func(string, []byte) (any, error)                  `json:"-"`
	RunContext  func(context.Context, string, []byte) (any, error) `json:"-"`
}

// ToolOf describes an offline operation and validates each request before
// opening the store. A remote host also validates this published schema.
func ToolOf[In, Out any](name, description string, run func(context.Context, string, In) (Out, error)) Tool {
	return WithContract(name, description, run, Contract{})
}

// Contract refines the inferred schema and optionally validates field
// combinations using the original object, before decoding to typed inputs.
type Contract struct {
	Refine func(*jsonschema.Schema)
	Check  func(map[string]any) error
}

func WithContract[In, Out any](name, description string, run func(context.Context, string, In) (Out, error), contract Contract) Tool {
	input, err := jsonschema.For[In](nil)
	if err != nil {
		panic(err)
	}
	output, err := jsonschema.For[Out](nil)
	if err != nil {
		panic(err)
	}
	if contract.Refine != nil {
		contract.Refine(input)
	}
	checked, err := input.Resolve(nil)
	if err != nil {
		panic(err)
	}
	invoke := func(ctx context.Context, root string, b []byte) (any, error) {
		obj, err := checkedObject(checked, b)
		if err != nil {
			return nil, err
		}
		if contract.Check != nil {
			if err := contract.Check(obj); err != nil {
				return nil, err
			}
		}
		var q In
		if json.Unmarshal(b, &q) != nil {
			return nil, invalidRequest()
		}
		return run(ctx, root, q)
	}
	return Tool{Name: name, Description: description, Input: input, Output: output, RunContext: invoke,
		Run: func(root string, b []byte) (any, error) { return invoke(context.Background(), root, b) }}
}

func invalidRequest() error {
	return &snapshot.Error{Code: "invalid_request", Message: "expected one JSON object matching the input schema"}
}

func ValidateRequest(checked *jsonschema.Resolved, b []byte) error {
	_, err := checkedObject(checked, b)
	return err
}

func checkedObject(checked *jsonschema.Resolved, b []byte) (map[string]any, error) {
	if len(b) > MaxRequest {
		return nil, &snapshot.Error{Code: "budget_exceeded", Message: "request exceeds 4096 bytes"}
	}
	var obj map[string]any
	if !jsoncheck.UniqueJSON(b) || json.Unmarshal(b, &obj) != nil || obj == nil || checked.Validate(obj) != nil {
		return nil, invalidRequest()
	}
	return obj, nil
}
