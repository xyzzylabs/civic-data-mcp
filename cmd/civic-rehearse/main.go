// Command civic-rehearse verifies a complete measurement-only slice over
// preconnected pipes. It takes no file paths, URLs or operator credentials.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"reflect"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxPage = 256 << 10

// Check the v1 reader's exact, compact serialization. A permissive unmarshal
// alone would silently fill missing counts, discard fields or accept duplicate keys.
func decode(raw []byte, dst any) error {
	if len(raw) > maxPage || json.Unmarshal(raw, dst) != nil {
		return rejected
	}
	canonical, e := json.Marshal(dst)
	if e != nil || !bytes.Equal(canonical, raw) {
		return rejected
	}
	return nil
}

func direct(in io.Reader, out io.Writer) request {
	responses := bufio.NewReaderSize(in, maxPage+1)
	send := json.NewEncoder(out)
	return func(ctx context.Context, tool string, args, dst any) error {
		msg := struct {
			Tool      string `json:"tool"`
			Arguments any    `json:"arguments"`
		}{tool, args}
		if ctx.Err() != nil || send.Encode(msg) != nil {
			return rejected
		}
		line, e := responses.ReadSlice('\n')
		if e != nil {
			return rejected
		}
		return decode(line[:len(line)-1], dst)
	}
}

// Bound each response before the MCP SDK's JSON decoder can allocate it.
// MCP carries both a serialized text result and structured content.
type frames struct {
	input io.Reader
	size  int
}

func (f *frames) Read(p []byte) (int, error) {
	n, e := f.input.Read(p)
	for _, b := range p[:n] {
		if b == '\n' {
			f.size = 0
			continue
		}
		f.size++
		if f.size > 1<<20 {
			return 0, rejected
		}
	}
	return n, e
}

func surface(init *mcp.InitializeResult, tools *mcp.ListToolsResult) bool {
	if init == nil || init.Instructions != "" || init.ServerInfo == nil || init.ServerInfo.Name != "measurement-window" || len(init.Meta) > 0 {
		return false
	}
	c := init.Capabilities
	if c == nil || c.Tools == nil || c.Prompts != nil || c.Resources != nil || c.Completions != nil || len(c.Extensions) > 0 || len(c.Experimental) > 0 {
		return false
	}
	if tools == nil || len(tools.Tools) != 2 || tools.NextCursor != "" || len(tools.Meta) > 0 {
		return false
	}
	types := map[string]bool{"list_areas": true, "read_window": true}
	for _, t := range tools.Tools {
		if t == nil || !types[t.Name] || t.Annotations == nil || !t.Annotations.ReadOnlyHint || t.InputSchema == nil || t.OutputSchema == nil {
			return false
		}
		delete(types, t.Name)
	}
	return len(types) == 0
}

func checkedResult(res *mcp.CallToolResult, dst any) error {
	if res == nil || res.IsError || len(res.Content) != 1 || len(res.Meta) != 0 {
		return rejected
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok || text == nil {
		return rejected
	}
	raw := []byte(text.Text)
	if decode(raw, dst) != nil {
		return rejected
	}
	var fallback any
	if json.Unmarshal(raw, &fallback) != nil || !reflect.DeepEqual(fallback, res.StructuredContent) {
		return rejected
	}
	return nil
}

func overMCP(ctx context.Context, in io.Reader, out io.WriteCloser) (receipt, error) {
	client := mcp.NewClient(&mcp.Implementation{Name: "measurement-rehearsal", Version: "1.0.0"}, &mcp.ClientOptions{
		Logger: slog.New(slog.DiscardHandler), Capabilities: &mcp.ClientCapabilities{},
	})
	conn, e := client.Connect(ctx, &mcp.IOTransport{Reader: io.NopCloser(&frames{input: in}), Writer: out}, nil)
	if e != nil {
		return receipt{}, rejected
	}
	defer conn.Close()
	tools, e := conn.ListTools(ctx, nil)
	if e != nil || !surface(conn.InitializeResult(), tools) {
		return receipt{}, rejected
	}
	return scan(ctx, func(ctx context.Context, tool string, args, dst any) error {
		res, e := conn.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if e != nil {
			return rejected
		}
		return checkedResult(res, dst)
	})
}

func run(ctx context.Context, mode string, in io.Reader, out io.WriteCloser) (receipt, error) {
	switch mode {
	case "direct":
		return scan(ctx, direct(in, out))
	case "mcp":
		return overMCP(ctx, in, out)
	default:
		return receipt{}, rejected
	}
}

func execute() error {
	if len(os.Args) != 2 {
		return rejected
	}
	report := os.NewFile(3, "receipt")
	if report == nil {
		return rejected
	}
	defer report.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	// A blocked control pipe must not keep this dedicated process alive.
	result := make(chan receipt, 1)
	go func() {
		r, e := run(ctx, os.Args[1], os.Stdin, os.Stdout)
		if e == nil {
			result <- r
		}
		close(result)
	}()
	select {
	case <-ctx.Done():
		return rejected
	case r, ok := <-result:
		if !ok || ctx.Err() != nil {
			return rejected
		}
		return json.NewEncoder(report).Encode(r)
	}
}

func main() {
	if execute() != nil {
		fmt.Fprintln(os.Stderr, "rehearsal rejected")
		os.Exit(1)
	}
}
