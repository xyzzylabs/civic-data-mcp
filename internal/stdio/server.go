// Package stdio exposes the same offline and extended tool contracts to MCP.
package stdio

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/version"
)

// Serve keeps the transport independent of the selected implementation.
func Serve(ctx context.Context, root string, tools []module.Tool) error {
	server := mcp.NewServer(&mcp.Implementation{Name: "civic-data-mcp", Version: version.Version}, nil)
	// Bound concurrent snapshot reads. Reject excess work instead of queueing.
	slots := make(chan struct{}, 2)
	for _, t := range tools {
		server.AddTool(&mcp.Tool{
			Name: t.Name, Description: t.Description, InputSchema: t.Input, OutputSchema: t.Output,
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: t.Name != "prepare_dataset" && t.Name != "capture_portal" && t.Name != "prepare_gtfs" && t.Name != "capture_gtfs"},
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				return toolError(&snapshot.Error{Code: "budget_exceeded", Message: "server busy"}), nil
			}
			v, err := t.RunContext(ctx, root, req.Params.Arguments)
			if err != nil {
				return toolError(err), nil
			}
			b, err := json.Marshal(v)
			if err != nil {
				return nil, err
			}
			return &mcp.CallToolResult{StructuredContent: v, Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil
		})
	}
	return server.Run(ctx, &mcp.StdioTransport{})
}
func toolError(err error) *mcp.CallToolResult {
	var e *snapshot.Error
	if !errors.As(err, &e) {
		e = &snapshot.Error{Code: "internal_error", Message: "query failed"}
	}
	b, _ := json.Marshal(e)
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}
}
