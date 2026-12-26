package stdio

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

const addr = "127.0.0.1:41238"

var testToken = strings.Repeat("x", 32)

func TestHTTPFlags(t *testing.T) {
	for _, a := range []string{"", ":8080", "0.0.0.0:80", "localhost:8080", "[::1]:8080", "127.0.0.1:0", "127.0.0.1:8080/mcp", addr} {
		var transport Transport
		f := flag.NewFlagSet("server", flag.ContinueOnError)
		f.SetOutput(io.Discard)
		transport.Register(f)
		if (f.Parse([]string{"-http", a}) == nil) != (a == addr) {
			t.Fatalf("unexpected address acceptance: %q", a)
		}
		if a == addr && f.Parse([]string{"-http", a}) == nil {
			t.Fatal("duplicate HTTP switch")
		}
	}
	for _, s := range []string{"", "bad", strings.Repeat("a", 129), testToken + "\n"} {
		t.Setenv("CIVIC_MCP_TOKEN", s)
		if err := (Transport{HTTP: addr}).Serve(t.Context(), t.TempDir(), nil); err == nil || !strings.Contains(err.Error(), "CIVIC_MCP_TOKEN") {
			t.Fatal("invalid configuration reached listener")
		}
	}
}

func TestHTTPBoundaries(t *testing.T) {
	h := localHandler(newServer(t.TempDir(), nil), addr, testToken)
	auth := "Bearer " + testToken
	for _, c := range []struct {
		host, origin, auth, path, method string
		code                             int
	}{
		{addr, "", "", "/mcp", "POST", 401},
		{addr, "", "Bearer invalid", "/mcp", "POST", 401},
		{"evil.invalid", "", auth, "/mcp", "POST", 403},
		{addr, "null", auth, "/mcp", "POST", 403},
		{addr, "https://evil.invalid", auth, "/mcp", "POST", 403},
		{addr, "http://127.0.0.1:1234", auth, "/mcp", "POST", 403},
		{addr, "", auth, "/mcp?access_token=X", "POST", 404},
		{addr, "", auth, "/other", "POST", 404},
		{addr, "", auth, "/mcp", "GET", 405},
		{addr, "", auth, "/mcp", "DELETE", 405},
		{addr, "http://" + addr, auth, "/mcp", "POST", 413},
	} {
		r := httptest.NewRequest(c.method, "http://"+c.host+c.path, bytes.NewReader(make([]byte, maxEnvelope+1)))
		r.Header.Set("Authorization", c.auth)
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.code || strings.Contains(w.Body.String(), testToken) || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s: got %d want %d", c.method, c.path, w.Code, c.code)
		}
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func sampleTool(name string) module.Tool {
	type row struct {
		Valid int `json:"valid"`
	}
	type result struct {
		Rows []row `json:"rows"`
	}
	return module.ToolOf(name, "Test tool", func(context.Context, string, struct{}) (result, error) { return result{[]row{{7}}}, nil })
}

func TestStreamableHTTP(t *testing.T) {
	server := newServer(t.TempDir(), []module.Tool{sampleTool("analyze_table"), sampleTool("doctor"), sampleTool("plan_query"), sampleTool("find_source")})
	url := "http://" + addr + "/mcp"
	h := localHandler(server, addr, testToken)
	var next http.RoundTripper = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.Body != nil {
			defer r.Body.Close()
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Result(), nil
	})
	// The default test drives the entire SDK protocol without requiring a
	// listening socket. Opt into the same test over TCP on a loopback host.
	if os.Getenv("CIVIC_HTTP_TEST") == "1" {
		s := httptest.NewUnstartedServer(nil)
		s.Config.Handler = localHandler(server, s.Listener.Addr().String(), testToken)
		s.Start()
		defer s.Close()
		next = s.Client().Transport
		url = s.URL + "/mcp"
	}
	httpClient := &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		r := req.Clone(req.Context())
		r.Header.Set("Authorization", "Bearer "+testToken)
		return next.RoundTrip(r)
	})}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "qa", Version: "1"}, nil)
	conn, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: url, HTTPClient: httpClient, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	tools, err := conn.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 4 {
		t.Fatal("unexpected tools", err)
	}
	for _, tool := range tools.Tools {
		if (tool.Meta["ui"] != nil) != (tool.Name == "analyze_table") {
			t.Fatal("wrong UI tool", tool.Name)
		}
	}
	prompts, err := conn.ListPrompts(ctx, nil)
	if err != nil || len(prompts.Prompts) != 4 {
		t.Fatal("unexpected prompts", err)
	}
	p, err := conn.GetPrompt(ctx, &mcp.GetPromptParams{Name: "plan_local", Arguments: map[string]string{"question": "street trees"}})
	if err != nil || !strings.Contains(p.Messages[0].Content.(*mcp.TextContent).Text, "street trees") {
		t.Fatal("prompt missing", err)
	}
	if _, err := conn.GetPrompt(ctx, &mcp.GetPromptParams{Name: "plan_local"}); err == nil {
		t.Fatal("accepted missing question")
	}
	if _, err := conn.GetPrompt(ctx, &mcp.GetPromptParams{Name: "plan_local", Arguments: map[string]string{"question": strings.Repeat("ø", 161)}}); err == nil {
		t.Fatal("accepted oversized question")
	}
	question := "¿Qué fuente mide el consumo de energía?\n\"electricidad\""
	q, err := conn.GetPrompt(ctx, &mcp.GetPromptParams{Name: "choose_source", Arguments: map[string]string{"question": question}})
	quoted, _ := json.Marshal(question)
	if err != nil || len(q.Messages) != 1 {
		t.Fatal("missing source discovery prompt", err)
	}
	text := q.Messages[0].Content.(*mcp.TextContent).Text
	if !strings.Contains(text, "find_source") || !strings.HasSuffix(text, string(quoted)) {
		t.Fatal("prompt must forward a quoted question to find_source")
	}
	if _, err := conn.GetPrompt(ctx, &mcp.GetPromptParams{Name: "choose_source", Arguments: map[string]string{"question": strings.Repeat("ø", 240)}}); err != nil {
		t.Fatal("rejected 240-character question", err)
	}
	for _, args := range []map[string]string{nil, {"question": "  "}, {"question": strings.Repeat("ø", 241)}, {"question": "electricity", "preferred": "publisher"}} {
		if _, err := conn.GetPrompt(ctx, &mcp.GetPromptParams{Name: "choose_source", Arguments: args}); err == nil {
			t.Fatal("accepted invalid discovery prompt arguments")
		}
	}
	res, err := conn.ListResources(ctx, nil)
	if err != nil || len(res.Resources) != 3 {
		t.Fatal("unexpected resources", err)
	}
	for _, uri := range []string{viewURI, "civic://server/tools", "civic://server/guide", schemaPrefix + "analyze_table"} {
		b, err := conn.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
		if err != nil || len(b.Contents) != 1 || b.Contents[0].URI != uri {
			t.Fatal("missing", uri, err)
		}
		c := b.Contents[0]
		switch c.MIMEType {
		case viewType:
			if uri != viewURI || !strings.Contains(c.Text, "ui/initialize") || c.Meta["ui"] == nil {
				t.Fatal("missing MCP app")
			}
		case "application/json":
			if !json.Valid([]byte(c.Text)) {
				t.Fatal("invalid JSON resource")
			}
		case "text/markdown":
			if !strings.Contains(c.Text, "doctor") {
				t.Fatal("missing guide")
			}
		default:
			t.Fatal("unexpected type", c.MIMEType)
		}
	}
	if _, err := conn.ReadResource(ctx, &mcp.ReadResourceParams{URI: schemaPrefix + "disabled"}); err == nil {
		t.Fatal("read missing schema")
	}
	result, err := conn.CallTool(ctx, &mcp.CallToolParams{Name: "analyze_table", Arguments: map[string]any{}})
	if err != nil || result.IsError || result.Meta["ui"] == nil || result.StructuredContent == nil || result.Content[0].(*mcp.TextContent).Text != `{"rows":[{"valid":7}]}` {
		t.Fatal("unexpected result", err)
	}
}

func TestHiddenCapabilities(t *testing.T) {
	ctx := t.Context()
	server := newServer(t.TempDir(), []module.Tool{sampleTool("read_table")})
	c, s := mcp.NewInMemoryTransports()
	session, err := server.Connect(ctx, s, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "qa", Version: "1"}, nil).Connect(ctx, c, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	list, err := client.ListResources(ctx, nil)
	if err != nil || len(list.Resources) != 2 {
		t.Fatal("unavailable view", err)
	}
	if _, err := client.GetPrompt(ctx, &mcp.GetPromptParams{Name: "inspect_store"}); err == nil {
		t.Fatal("disabled tool in prompts")
	}
	if _, err := client.GetPrompt(ctx, &mcp.GetPromptParams{Name: "choose_source", Arguments: map[string]string{"question": "electricity"}}); err == nil {
		t.Fatal("source discovery prompt exposed without the reader")
	}
	if _, err := client.ReadResource(ctx, &mcp.ReadResourceParams{URI: viewURI}); err == nil {
		t.Fatal("disabled app")
	}
}

func TestOneHTTPEnvelope(t *testing.T) {
	h := localHandler(newServer(t.TempDir(), []module.Tool{sampleTool("doctor")}), addr, testToken)
	for _, tc := range []struct {
		body     string
		code     int
		contains string
	}{
		{`[{"method":"tools/list"}]`, 400, ""},
		{`{"method":"tools/list","method":"tools/list"}`, 400, ""},
		{strings.Repeat("x", maxEnvelope+1), 413, ""},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"doctor"}}`, 200, `"valid":7`},
		{`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"doctor","arguments":null}}`, 200, `"isError":true`},
	} {
		r := httptest.NewRequest("POST", "http://"+addr+"/mcp", strings.NewReader(tc.body))
		r.ContentLength = -1
		r.Header.Set("Authorization", "Bearer "+testToken)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.contains) {
			t.Errorf("want %d %q, got %d %s", tc.code, tc.contains, w.Code, w.Body.String())
		}
	}
}
