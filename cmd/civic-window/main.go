// Command civic-window reads a pinned sanitized view in its working directory.
// It is intentionally built separately from every operator command.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xyzzylabs/civic-data-mcp/internal/window"
	"io"
	"log/slog"
	"os"
)

type transport struct{}
type guarded struct{ mcp.Connection }

func (transport) Connect(ctx context.Context) (mcp.Connection, error) {
	c, e := (&mcp.StdioTransport{}).Connect(ctx)
	if e != nil {
		return nil, e
	}
	return guarded{c}, nil
}

// Protocol errors (including unknown tools and resources) must not echo
// caller-controlled names, paths, URIs or validation details.
func (c guarded) Write(ctx context.Context, m jsonrpc.Message) error {
	if resp, ok := m.(*jsonrpc.Response); ok && resp.Error != nil {
		clean := *resp
		clean.Error = &jsonrpc.Error{Code: jsonrpc.CodeInvalidRequest, Message: "request rejected"}
		m = &clean
	}
	return c.Connection.Write(ctx, m)
}

type tool struct {
	meta *mcp.Tool
	call func([]byte) (any, error)
}

func define[Q, R any](name, desc string, run func(Q) (R, error)) tool {
	in, _ := jsonschema.For[Q](nil)
	out, _ := jsonschema.For[R](nil)
	one, max, zero := 1.0, float64(window.MaxLimit), 0.0
	in.Properties["limit"].Minimum = &one
	in.Properties["limit"].Maximum = &max
	for _, field := range []string{"offset", "start"} {
		if p := in.Properties[field]; p != nil {
			p.Minimum = &zero
		}
	}
	if p := in.Properties["area_id"]; p != nil {
		p.Pattern = "^[a-f0-9]{24}$"
	}
	return tool{&mcp.Tool{Name: name, Description: desc, InputSchema: in, OutputSchema: out, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(raw []byte) (any, error) {
		if len(raw) > 1024 {
			return nil, window.Err
		}
		// Accept exactly the declared non-null keys, once each, in either transport.
		dec := json.NewDecoder(bytes.NewReader(raw))
		if tok, e := dec.Token(); e != nil || tok != json.Delim('{') {
			return nil, window.Err
		}
		seen := map[string]bool{}
		for dec.More() {
			k, e := dec.Token()
			s, ok := k.(string)
			if e != nil || !ok || seen[s] || in.Properties[s] == nil {
				return nil, window.Err
			}
			seen[s] = true
			tok, e := dec.Token()
			if e != nil || tok == nil {
				return nil, window.Err
			}
			if _, nested := tok.(json.Delim); nested {
				return nil, window.Err
			}
		}
		var q Q
		if len(seen) != len(in.Properties) || json.Unmarshal(raw, &q) != nil {
			return nil, window.Err
		}
		return run(q)
	}}
}
func tools(r *window.Reader) []tool {
	return []tool{
		define("list_areas", "List opaque areas and relative positions in metres. Hours are elapsed slots starting at zero. Use offset 0 for the first page.", r.List),
		define("read_window", "Read one area from a relative start hour. Noise is a median in dB. Bike change is a median absolute fraction. Null means unknown. Counts refer to instruments. Weekdays start at Monday 1. Fold 1 marks a repeated local hour.", r.Read),
	}
}

func execute(args []string) error {
	if len(args) < 1 || len(args) > 2 {
		return window.Err
	}
	r, e := window.Open(".", args[0])
	if e != nil {
		return window.Err
	}
	// Only the launching operator can select the wire protocol.
	if len(args) == 2 && (args[1] == "direct" || args[1] == "pinned-mcp") {
		r, e = r.Pinned()
		if e != nil {
			return window.Err
		}
		if args[1] == "direct" {
			return direct(os.Stdin, os.Stdout, tools(r))
		}
		args = args[:1]
	}
	ops := tools(r)
	if len(args) == 2 {
		for _, op := range ops {
			if op.meta.Name == args[1] {
				b, e := io.ReadAll(io.LimitReader(os.Stdin, 1025))
				if e != nil {
					return window.Err
				}
				res, e := op.call(b)
				if e != nil {
					return window.Err
				}
				return json.NewEncoder(os.Stdout).Encode(res)
			}
		}
		return window.Err
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "measurement-window", Version: "1.0.0"}, &mcp.ServerOptions{Logger: slog.New(slog.DiscardHandler)})
	slots := make(chan struct{}, 2)
	for _, op := range ops {
		server.AddTool(op.meta, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				return nil, window.Err
			}
			res, e := op.call(req.Params.Arguments)
			if e != nil {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "request rejected"}}}, nil
			}
			b, e := json.Marshal(res)
			if e != nil || len(b) > 256<<10 {
				return nil, window.Err
			}
			return &mcp.CallToolResult{StructuredContent: res, Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil
		})
	}
	return server.Run(context.Background(), transport{})
}
func main() {
	if execute(os.Args[1:]) != nil {
		fmt.Fprintln(os.Stderr, "window unavailable or invalid request")
		os.Exit(1)
	}
}

// direct is a bounded, newline-delimited control transport. It shares the
// exact two read handlers, argument checks and response shapes with MCP.
func direct(in io.Reader, out io.Writer, ops []tool) error {
	s := bufio.NewScanner(in)
	s.Buffer(make([]byte, 2048), 2048)
	enc := json.NewEncoder(out)
	for s.Scan() {
		var name string
		var arguments json.RawMessage
		d := json.NewDecoder(bytes.NewReader(s.Bytes()))
		if first, err := d.Token(); err != nil || first != json.Delim('{') {
			return window.Err
		}
		for d.More() {
			field, err := d.Token()
			if err != nil {
				return window.Err
			}
			switch field {
			case "tool":
				if name != "" || d.Decode(&name) != nil || name == "" {
					return window.Err
				}
			case "arguments":
				if arguments != nil || d.Decode(&arguments) != nil {
					return window.Err
				}
			default:
				return window.Err
			}
		}
		if end, err := d.Token(); err != nil || end != json.Delim('}') || d.Decode(new(any)) != io.EOF {
			return window.Err
		}
		found := false
		for _, op := range ops {
			if op.meta.Name == name {
				res, e := op.call(arguments)
				if e != nil || enc.Encode(res) != nil {
					return window.Err
				}
				found = true
				break
			}
		}
		if !found {
			return window.Err
		}
	}
	return s.Err()
}
