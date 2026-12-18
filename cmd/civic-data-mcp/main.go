// Command civic-data-mcp offers only read-only stdio queries.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xyzzylabs/civic-data-mcp/internal/service"
	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
)

func main() {
	root := flag.String("store", "", "private local store")
	flag.Parse()
	if *root == "" || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: civic-data-mcp -store DIR")
		os.Exit(2)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "civic-data-mcp", Version: service.Version}, nil)
	// Bound concurrent snapshot reads. Reject excess work instead of queueing.
	slots := make(chan struct{}, 2)
	for _, t := range service.Tools {
		server.AddTool(&mcp.Tool{
			Name: t.Name, Description: t.Description, InputSchema: t.Input, OutputSchema: t.Output,
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
		}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				return toolError(&snapshot.Error{Code: "budget_exceeded", Message: "server busy"}), nil
			}
			v, err := t.Run(*root, req.Params.Arguments)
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
	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		fmt.Fprintln(os.Stderr, "stdio server stopped with an error")
		os.Exit(1)
	}
}

func toolError(err error) *mcp.CallToolResult {
	var e *snapshot.Error
	if !errors.As(err, &e) {
		e = &snapshot.Error{Code: "internal_error", Message: "query failed"}
	}
	b, _ := json.Marshal(e)
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}
}
