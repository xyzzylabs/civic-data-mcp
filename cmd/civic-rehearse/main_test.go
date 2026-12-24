package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xyzzylabs/civic-data-mcp/internal/window"
)

func id(n int) string { return fmt.Sprintf("%024x", n) }
func one() (window.Areas, window.Results) {
	eligible := uint16(1)
	zero := 0.0
	noise := window.Measure{Reporting: 1, Fresh: 1, Usable: 1, Active: 1, Eligible: &eligible, Value: &zero, Flags: []string{}}
	bikes := window.Measure{Reason: "missing_bicing_pair", Flags: []string{"no_reports"}}
	areas := window.Areas{Hours: 2, Count: 1, Cells: []window.Cell{{ID: id(0)}}}
	page := window.Results{Area: id(0), Rows: []window.Row{
		{Tick: window.Tick{ID: id(1), Hour: 2, Weekday: 7}, Noise: noise, Bikes: noise},
		{Tick: window.Tick{ID: id(2), Hour: 2, Weekday: 7, Fold: 1}, Relative: 1, Noise: bikes, Bikes: bikes},
	}}
	return areas, page
}

func TestWires(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	areas, page := one()
	var replies, requests bytes.Buffer
	enc := json.NewEncoder(&replies)
	enc.Encode(areas)
	enc.Encode(page)
	want, e := scan(ctx, direct(&replies, &requests))
	if e != nil || want.BothUsable != 1 || want.Empty != 1 || want.NoiseMasked != 1 || want.BikesMasked != 1 || want.Rows != 2 || want.Areas != 1 || want.Hours != 2 || want.FirstArea != id(0) || want.FirstHour != id(1) || want.LastHour != id(2) {
		t.Fatal(want, e)
	}
	if strings.Count(requests.String(), "\n") != 2 || !strings.Contains(requests.String(), `"start":0,"limit":96`) {
		t.Fatal(requests.String())
	}
	var transcript bytes.Buffer
	enc = json.NewEncoder(&transcript)
	enc.Encode(areas.Cells[0])
	for _, row := range page.Rows {
		enc.Encode(row)
	}
	if want.Digest != window.Hash(transcript.Bytes()) {
		t.Fatal("wrong measurement digest")
	}

	server := mcp.NewServer(&mcp.Implementation{Name: "measurement-window", Version: "1.0.0"}, nil)
	for name, result := range map[string]any{"list_areas": areas, "read_window": page} {
		obj := map[string]any{"type": "object"}
		server.AddTool(&mcp.Tool{Name: name, InputSchema: obj, OutputSchema: obj, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			b, _ := json.Marshal(result)
			return &mcp.CallToolResult{StructuredContent: result, Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil
		})
	}
	si, co := io.Pipe()
	ci, so := io.Pipe()
	defer ci.Close()
	defer co.Close()
	done := make(chan error, 1)
	go func() { done <- server.Run(ctx, &mcp.IOTransport{Reader: si, Writer: so}) }()
	got, e := run(ctx, "mcp", ci, co)
	if e != nil || got != want {
		t.Fatal(got, e)
	}
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-ctx.Done():
		t.Fatal("unclosed server")
	}
}

func TestBadSurface(t *testing.T) {
	init := &mcp.InitializeResult{ServerInfo: &mcp.Implementation{Name: "measurement-window"}, Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}}}
	tools := &mcp.ListToolsResult{}
	for _, name := range []string{"list_areas", "read_window"} {
		tools.Tools = append(tools.Tools, &mcp.Tool{Name: name, InputSchema: 1, OutputSchema: 1, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}})
	}
	if !surface(init, tools) {
		t.Fatal("rejected fixed tools")
	}
	init.Instructions = "private-canary"
	if surface(init, tools) {
		t.Fatal("accepted server instruction")
	}
	init.Instructions = ""
	init.Capabilities.Prompts = &mcp.PromptCapabilities{}
	if surface(init, tools) {
		t.Fatal("accepted prompts")
	}
	init.Capabilities.Prompts = nil
	tools.Tools[1].Name = "private-canary"
	if surface(init, tools) {
		t.Fatal("accepted extra tool")
	}
	tools.Tools[1].Name = "list_areas"
	if surface(init, tools) {
		t.Fatal("duplicate tool")
	}
	tools.Tools[1].Name = "read_window"
	tools.Tools[1].Annotations.ReadOnlyHint = false
	if surface(init, tools) {
		t.Fatal("accepted writable tool")
	}
}

func TestWireErrors(t *testing.T) {
	for _, s := range []string{string(bytes.Repeat([]byte("x"), maxPage+1)) + "\n", `{"hours":1,"areas":1,"cells":[]}`, `{"hours":1,"areas":1,"cells":[],"path":"private-canary"}` + "\n", `{"hours":1,"hours":1,"areas":1,"cells":[]}` + "\n", `{"hours":1,"areas":1}` + "\n"} {
		if err := direct(strings.NewReader(s), io.Discard)(t.Context(), "list_areas", window.Page{}, new(window.Areas)); err == nil {
			t.Fatal("accepted malformed reply")
		}
	}
	if _, e := io.ReadAll(&frames{input: strings.NewReader(strings.Repeat("x", 1<<20+1))}); e == nil {
		t.Fatal("unbounded line")
	}
	valid, _ := one()
	raw, _ := json.Marshal(valid)
	r := &mcp.CallToolResult{StructuredContent: map[string]any{"key": "hidden"}, Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}}}
	if checkedResult(r, new(window.Areas)) == nil {
		t.Fatal("different structured output")
	}
	if _, e := run(t.Context(), "online", nil, nil); e == nil {
		t.Fatal("unexpected mode")
	}
}

func TestInvalidMeasurement(t *testing.T) {
	_, onePage := one()
	base := onePage.Rows[0].Noise
	for _, change := range []func(*window.Measure){
		func(m *window.Measure) { m.Reporting = 0 },
		func(m *window.Measure) { m.Fresh = 0 },
		func(m *window.Measure) { m.Active = 0 },
		func(m *window.Measure) { m.Value = nil },
		func(m *window.Measure) { v := math.Inf(1); m.Value = &v },
		func(m *window.Measure) { m.Eligible = nil },
		func(m *window.Measure) { m.Reason = "missing_bicing_pair" },
		func(m *window.Measure) { m.Flags = []string{"hidden"} },
		func(m *window.Measure) { m.Flags = []string{"no_reports", "no_reports"} },
	} {
		m := base
		change(&m)
		if validMeasure(m) {
			t.Fatal("inconsistent observation")
		}
	}
}

func TestPagination(t *testing.T) {
	const count = 97
	const hours = 101
	calls := 0
	query := func(ctx context.Context, tool string, args, dst any) error {
		calls++
		switch q := args.(type) {
		case window.Page:
			if q.Limit != 96 || tool != "list_areas" {
				t.Fatal("bad area request")
			}
			v := dst.(*window.Areas)
			v.Count, v.Hours = count, hours
			end := min(count, q.Offset+q.Limit)
			for i := q.Offset; i < end; i++ {
				v.Cells = append(v.Cells, window.Cell{ID: id(i), X: i * 250})
			}
			if end < count {
				v.Next = &end
			}
		case window.Query:
			if q.Limit != 96 || tool != "read_window" {
				t.Fatal("bad hour request")
			}
			v := dst.(*window.Results)
			v.Area = q.Area
			end := min(hours, q.Start+q.Limit)
			m := window.Measure{Flags: []string{"no_reports"}, Reason: "missing_noise_archive"}
			for i := q.Start; i < end; i++ {
				v.Rows = append(v.Rows, window.Row{Relative: i, Tick: window.Tick{ID: id(1000 + i), Weekday: i/24 + 1, Hour: i % 24}, Noise: m, Bikes: m})
			}
			if end < hours {
				v.Next = &end
			}
		}
		return nil
	}
	got, err := scan(t.Context(), query)
	if err != nil || got.Rows != count*hours || got.Empty != got.Rows || got.NoiseMasked != got.Rows || calls != 2+2*count {
		t.Fatal(got, err, calls)
	}
	for _, mutate := range []func(any){
		func(v any) {
			if p, ok := v.(*window.Areas); ok {
				p.Cells[0].ID = "source"
			}
		},
		func(v any) {
			if p, ok := v.(*window.Areas); ok {
				p.Hours = 18000
				p.Count = 4000
			}
		},
		func(v any) {
			if p, ok := v.(*window.Areas); ok && len(p.Cells) > 1 {
				p.Next = nil
			}
		},
		func(v any) {
			if p, ok := v.(*window.Areas); ok && len(p.Cells) == 1 {
				p.Cells[0].ID = id(0)
			}
		},
		func(v any) {
			if p, ok := v.(*window.Results); ok && p.Area == id(1) {
				p.Rows[0].ID = id(9999)
			}
		},
		func(v any) {
			if p, ok := v.(*window.Results); ok {
				p.Rows[1].ID = p.Rows[0].ID
			}
		},
		func(v any) {
			if p, ok := v.(*window.Results); ok {
				p.Rows[1].Relative = 9
			}
		},
		func(v any) {
			if p, ok := v.(*window.Results); ok {
				p.Rows = p.Rows[:1]
			}
		},
		func(v any) {
			if p, ok := v.(*window.Results); ok {
				p.Rows[1].Hour = 2
			}
		},
		func(v any) {
			if p, ok := v.(*window.Results); ok {
				p.Area = "hidden"
			}
		},
	} {
		got, err = scan(t.Context(), func(ctx context.Context, tool string, args, dst any) error {
			e := query(ctx, tool, args, dst)
			mutate(dst)
			return e
		})
		if err == nil || got != (receipt{}) {
			t.Fatal("accepted bad page", got)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := scan(ctx, query); e == nil {
		t.Fatal("ignored cancellation")
	}
}

func TestClock(t *testing.T) {
	prev := window.Tick{ID: id(1), Weekday: 7, Hour: 1}
	next := window.Tick{ID: id(2), Weekday: 7, Hour: 3}
	if !tickValid([]window.Tick{prev}, next) {
		t.Fatal("spring skip")
	}
	prev.Weekday, next.Weekday = 1, 1
	if tickValid([]window.Tick{prev}, next) {
		t.Fatal("missing elapsed slot")
	}
	prev.Weekday, prev.Hour, next.Weekday, next.Hour = 7, 23, 1, 0
	if !tickValid([]window.Tick{prev}, next) {
		t.Fatal("week transition")
	}
	next.Fold = 1
	if tickValid(nil, next) {
		t.Fatal("invalid fold")
	}
}
