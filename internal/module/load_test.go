package module

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type question struct {
	ID string `json:"id"`
}
type answer struct {
	Value string `json:"value"`
}

func exampleTool() Tool {
	return ToolOf("example", "A test operation", func(_ context.Context, root string, q question) (answer, error) {
		return answer{Value: root + q.ID}, nil
	})
}

func TestProviderContract(t *testing.T) {
	ctx := t.Context()
	ts := []Tool{exampleTool()}
	invoke := func(args []string, s string) (string, error) {
		b, err := serve(ctx, "demo", ts, args, strings.NewReader(s))
		return string(b), err
	}
	if s, err := invoke([]string{"schemas"}, ""); err != nil || !strings.Contains(s, Protocol) {
		t.Fatal(s, err)
	}
	args := []string{"-store", "a", "example"}
	if s, err := invoke(args, `{"id":"b"}`); err != nil || s != `{"value":"ab"}` {
		t.Fatal(s, err)
	}
	for _, s := range []string{"", "null", "[]", "{}", `{"id":2}`, `{"id":"a","ID":"b"}`, `{"id":"a"}{}`, `{"id":"a","path":"x"}`, strings.Repeat(" ", MaxRequest) + `{}`} {
		if _, err := invoke(args, s); err == nil {
			t.Fatalf("accepted %q", s)
		}
	}
	for _, args := range [][]string{{}, {"-online", "schemas"}, {"foo"}, {"-store", "a", "no_tool"}} {
		if _, err := invoke(args, `{"id":"a"}`); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

// Use a local test fixture independent of Go provider code. No network,
// arbitrary arguments or inherited environment are required.
func fixture(t *testing.T, manifest, body string) string {
	t.Helper()
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("requires a POSIX shell")
	}
	path := filepath.Join(t.TempDir(), "provider with spaces")
	s := "#!/bin/sh\nif [ \"$1\" = schemas ]; then\n printf '%s\\n' '" + manifest + "'\n exit 0\nfi\n" + body + "\n"
	if err := os.WriteFile(path, []byte(s), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func sample(t *testing.T) string {
	b, err := json.Marshal(Manifest{Protocol: Protocol, Name: "demo", Version: "1", Tools: []Tool{exampleTool()}})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestExternalProvider(t *testing.T) {
	ctx := t.Context()
	t.Setenv("CIVIC_TEST_UNRELATED", "private")
	path := fixture(t, sample(t), `
 [ -z "$CIVIC_TEST_UNRELATED" ] && [ "$1" = -store ] && [ "$2" = "/test path" ] && [ "$3" = example ] || exit 2
 printf '%s' '{"value":"ok"}'`)
	tools, info, err := Load(ctx, []Spec{{Path: path}}, map[string]string{"demo": "/test path"}, nil)
	if err != nil || len(tools) != 1 || len(info) != 1 || info[0].Name != "demo" {
		t.Fatal(info, err)
	}
	got, err := tools[0].Run("ignored", []byte(`{"id":"abc"}`))
	if err != nil || string(got.(json.RawMessage)) != `{"value":"ok"}` {
		t.Fatal(got, err)
	}
	if _, err = tools[0].Run("", []byte(`{"id":"abc","store":"other"}`)); err == nil {
		t.Fatal("unregistered argument")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = tools[0].RunContext(canceled, "", []byte(`{"id":"a"}`)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	lock := Lock{Protocol: Protocol, Modules: []Spec{{Name: "demo", Path: path, SHA256: info[0].SHA256}}}
	file := filepath.Join(t.TempDir(), "lock.json")
	b, _ := json.Marshal(lock)
	if err = os.WriteFile(file, b, 0600); err != nil {
		t.Fatal(err)
	}
	specs, err := ReadLock(file)
	if err != nil || len(specs) != 1 {
		t.Fatal(err)
	}
	if _, _, err = Load(ctx, specs, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("#!/bin/sh\nexit 2\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = ReadLock(file); err == nil {
		t.Fatal("accepted changed module")
	}
	if _, _, err = Load(ctx, specs, nil, nil); err == nil {
		t.Fatal("ran changed module")
	}
	_, err = tools[0].Run("", []byte(`{"id":"a"}`))
	var problem *snapshot.Error
	if !errors.As(err, &problem) || problem.Code != "module_changed" {
		t.Fatal(err)
	}
}

func TestProviderRejections(t *testing.T) {
	ctx := t.Context()
	ok := sample(t)
	for _, m := range []string{"null", "{}", ok + ok, strings.Replace(ok, Protocol, "unsupported", 1),
		strings.Replace(ok, `"name":"demo"`, `"name":"demo","name":"second"`, 1),
		strings.Replace(ok, "example", "-flag", 1), strings.Replace(ok, "example", "schemas", 1), strings.Replace(ok, "example", "capture_portal", 1),
		strings.Replace(ok, `"type":"object"`, `"type":"string"`, 1),
	} {
		if _, _, err := Load(ctx, []Spec{{Path: fixture(t, m, "exit 1")}}, nil, nil); err == nil {
			t.Fatalf("accepted %s", m)
		}
	}
	mod := Spec{Path: fixture(t, ok, "exit 1")}
	if _, _, err := Load(ctx, []Spec{mod}, nil, []string{"example"}); err == nil {
		t.Fatal("shadowed builtin")
	}
	if _, _, err := Load(ctx, []Spec{mod, mod}, nil, nil); err == nil {
		t.Fatal("duplicate provider")
	}
	if _, _, err := Load(ctx, []Spec{mod}, map[string]string{"missing": "/x"}, nil); err == nil {
		t.Fatal("unused mapping")
	}
	for _, tc := range []struct{ body, want string }{
		{`echo '[1]'`, "invalid_module_response"},
		{`echo '{"value":"abc","value":"x"}'`, "invalid_module_response"},
		{`echo '{"value":3}'`, "invalid_module_response"},
		{`echo 'internal failure' >&2; exit 1`, "module_error"},
		{`echo '{"code":"missing_file","message":"no rows"}' >&2; exit 1`, "missing_file"},
		{`printf '%5000s' x >&2; exit 1`, "budget_exceeded"},
	} {
		tools, _, err := Load(ctx, []Spec{{Path: fixture(t, ok, tc.body)}}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = tools[0].Run("/safe", []byte(`{"id":"a"}`))
		var se *snapshot.Error
		if !errors.As(err, &se) || se.Code != tc.want {
			t.Fatal(tc.want, err)
		}
	}
}

func TestProviderPipeLimit(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	go func() { defer w.Close(); fmt.Fprint(w, strings.Repeat("x", 1024)) }()
	dst := &boundedBuffer{limit: 32}
	if _, err = io.Copy(dst, r); err == nil || !dst.exceeded || dst.buf.Len() > dst.limit {
		t.Fatal(err, dst.buf.Len())
	}
}

func TestReservedHostOperations(t *testing.T) {
	for _, name := range []string{"answer_query", "execute_plan", "export_result", "list_portals", "browse_portal", "acquire_source", "capture_archive", "search_events_online", "export_source_handoff", "record_archive_permission", "search_source_alternatives", "search_missing_sources", "build_source_package", "search_archive_images", "capture_archive_image", "search_orthophotos", "capture_orthophoto", "capture_cadastre", "import_orthophoto", "import_cadastre", "import_archive_image", "capture_newspaper", "import_newspaper", "index_newspapers", "search_ahcb", "search_uab_press", "fetch_uab_press", "import_uab_press", "import_history_reference", "query_portal", "describe_portal_dataset", "search_portal"} {
		manifest := strings.Replace(sample(t), `"name":"example"`, `"name":"`+name+`"`, 1)
		path := fixture(t, manifest, "exit 1")
		if _, _, err := Load(t.Context(), []Spec{{Path: path}}, nil, nil); err == nil || !strings.Contains(err.Error(), "reserved") {
			t.Fatalf("expected rejection for %s: %v", name, err)
		}
	}
}
