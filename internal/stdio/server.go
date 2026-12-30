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

func toolAnnotations(name string) *mcp.ToolAnnotations {
	switch name {
	case "search_ahcb", "search_uab_press":
		online := true
		return &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &online}
	case "build_source_package":
		local, destructive := false, false
		return &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &local, DestructiveHint: &destructive, IdempotentHint: true}
	case "search_source_alternatives", "search_missing_sources", "search_events_online", "search_archive_images", "capture_archive_image", "search_orthophotos", "capture_orthophoto", "capture_cadastre", "acquire_resources", "acquire_source", "capture_archive", "capture_newspaper":
		// Acquisition can fetch public data and add verified pages even
		// though a preview or a cache hit leaves the store unchanged.
		online, destructive := true, false
		return &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &online, DestructiveHint: &destructive}
	case "prepare_dataset", "capture_portal", "prepare_gtfs", "capture_gtfs":
		return &mcp.ToolAnnotations{ReadOnlyHint: false}
	default:
		return &mcp.ToolAnnotations{ReadOnlyHint: true}
	}
}

func newServer(root string, tools []module.Tool) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "civic-data-mcp", Version: version.Version}, nil)
	registerResources(server, tools)
	// Bound concurrent snapshot reads. Reject excess work instead of queueing.
	slots := make(chan struct{}, 2)
	for _, t := range tools {
		server.AddTool(&mcp.Tool{
			Name: t.Name, Meta: viewMeta(t.Name), Description: t.Description, InputSchema: t.Input, OutputSchema: t.Output,
			Annotations: toolAnnotations(t.Name),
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
