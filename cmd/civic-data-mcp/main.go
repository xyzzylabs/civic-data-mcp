// Command civic-data-mcp offers offline stdio queries and optional source acquisition.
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
	measurements := flag.String("context-store", "", "optional read-only measurement store for join_gtfs_context")
	pack := flag.String("pack", "", "operator source pack")
	version := flag.Bool("version", false, "print build identity and exit")
	profile := flag.String("profile", "all", "all, core, geo, transport or research")
	online := flag.Bool("online", false, "allow public catalogue search and local installation")
	flag.Parse()
	if *version {
		if json.NewEncoder(os.Stdout).Encode(service.BuildInfo(true)) != nil {
			os.Exit(1)
		}
		return
	}
	tools, err := service.Profile(*pack, *online, *measurements, *profile)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if *root == "" || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: civic-data-mcp -store DIR [-context-store DIR] [-pack FILE] [-online] [-profile NAME]")
		os.Exit(2)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "civic-data-mcp", Version: service.Version}, nil)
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
			v, err := t.RunContext(ctx, *root, req.Params.Arguments)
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
