// Package stdio shares one MCP surface across stdio and local Streamable HTTP.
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
	return newServer(root, tools).Run(ctx, &mcp.StdioTransport{})
}

func newServer(root string, tools []module.Tool) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "civic-data-mcp", Version: version.Version}, nil)
	registerResources(server, tools)
	// Bound concurrent snapshot reads. Reject excess work instead of queueing.
	slots := make(chan struct{}, 2)
	for _, t := range tools {
		server.AddTool(&mcp.Tool{
			Name: t.Name, Meta: viewMeta(t.Name), Description: t.Description, InputSchema: t.Input, OutputSchema: t.Output,
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: t.Name != "prepare_dataset" && t.Name != "capture_portal" && t.Name != "prepare_gtfs" && t.Name != "capture_gtfs"},
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				return toolError(&snapshot.Error{Code: "budget_exceeded", Message: "server busy"}), nil
			}
			args := req.Params.Arguments
			if args == nil {
				args = json.RawMessage(`{}`)
			}
			v, err := t.RunContext(ctx, root, args)
			if err != nil {
				return toolError(err), nil
			}
			b, err := json.Marshal(v)
			if err != nil {
				return nil, err
			}
			return &mcp.CallToolResult{Meta: viewMeta(t.Name), StructuredContent: v, Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil
		})
	}
	return server
}
func toolError(err error) *mcp.CallToolResult {
	var e *snapshot.Error
	if !errors.As(err, &e) {
		e = &snapshot.Error{Code: "internal_error", Message: "query failed"}
	}
	b, _ := json.Marshal(e)
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}
}
