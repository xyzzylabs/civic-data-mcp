package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/window"
)

func TestControlSurface(t *testing.T) {
	op := define("list_areas", "test", func(p window.Page) (window.Page, error) { return p, nil })
	input := `{"tool":"list_areas","arguments":{"offset":0,"limit":1}}`
	var out bytes.Buffer
	if e := direct(strings.NewReader(input+"\n"+input+"\n"), &out, []tool{op}); e != nil || out.String() != strings.Repeat("{\"offset\":0,\"limit\":1}\n", 2) {
		t.Fatal(e)
	}
	for _, bad := range []string{
		`{"tool":"get_evidence","arguments":{"offset":0,"limit":1}}`,
		`{"tool":"read_window","tool":"list_areas","arguments":{"offset":0,"limit":1}}`,
		`{"tool":"list_areas","arguments":{},"arguments":{"offset":0,"limit":1}}`,
		`{"tool":"list_areas","arguments":{"offset":0,"limit":1,"path":"canary"}}`,
		`{"tool":"list_areas","arguments":{"offset":0,"offset":1,"limit":1}}`,
		`{"tool":"list_areas","arguments":{"offset":null,"limit":1}}`,
		`{"tool":"list_areas","arguments":{"offset":0,"limit":1},"switch_mode":true}`,
		strings.Repeat("X", 2048), input + input, input[:len(input)-1],
	} {
		out.Reset()
		if e := direct(strings.NewReader(bad), &out, []tool{op}); e == nil || out.Len() != 0 {
			t.Fatal("unapproved request returned data")
		}
	}
}
