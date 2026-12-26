package replay

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) (string, []byte, string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "store")
	install := func(ds, body string) string {
		path := filepath.Join(dir, "source.csv")
		check(t, os.WriteFile(path, []byte(body), 0600))
		p := portaljoin.TablePin{DatasetID: ds, URL: "https://example.org/data", AccessDate: "2025-01-01", Format: "csv", SHA256: snapshot.Hash([]byte(body))}
		b, err := json.Marshal(p)
		check(t, err)
		tab, err := portaljoin.ImportTable(root, path, bytes.NewReader(b))
		check(t, err)
		return tab.ID
	}
	one := install("a", "id;year\n01;2025\n02;2024")
	two := install("a", "id;year\n03;2023")
	three := install("b", "year;value\n2023;2\n2025;1")
	install("private", "data;never\nprivate;other")
	q := portaljoin.Request{Left: portaljoin.Input{TableIDs: []string{one, two}}, Right: portaljoin.Input{TableID: three}, Grain: "year", Limit: 1}
	request, err := json.Marshal(q)
	check(t, err)
	return root, request, filepath.Join(root, "portal-tables", one, "source")
}

func TestJoinReplay(t *testing.T) {
	root, b, path := fixture(t)
	for _, tool := range []string{"join_portals", "export_join"} {
		t.Run(tool, func(t *testing.T) {
			dir := t.TempDir()
			z := filepath.Join(dir, "q.zip")
			got, err := Export(root, "", tool, b, z)
			check(t, err)
			if got.Dependencies != 6 || got.RequestSHA256 != snapshot.Hash(b) {
				t.Fatal(got)
			}
			raw, err := os.ReadFile(z)
			check(t, err)
			if snapshot.Hash(raw) != got.ArchiveSHA256 {
				t.Fatal("archive hash mismatch")
			}
			if _, err := Export(root, "", tool, b, z); err == nil {
				t.Fatal("replaced existing archive")
			}
			again, err := Export(root, "", tool, b, z+"-again")
			check(t, err)
			if got != again {
				t.Fatal("nondeterministic export")
			}
			fresh := filepath.Join(dir, "new")
			summary, err := Restore(fresh, z, got.ArchiveSHA256)
			check(t, err)
			if got != summary {
				t.Fatal("restored a different result")
			}
			tables, err := os.ReadDir(filepath.Join(fresh, "portal-tables"))
			check(t, err)
			if len(tables) != 3 {
				t.Fatal("unrelated inputs copied")
			}
			if _, err := Restore(fresh, z, got.ArchiveSHA256); err == nil {
				t.Fatal("reused existing destination")
			}
			val, err := run(fresh, "", tool, b)
			check(t, err)
			switch value := val.(type) {
			case portaljoin.Result:
				if value.TotalPairs != 2 || len(value.Matches) != 1 {
					t.Fatal(value)
				}
			case portaljoin.ExportResult:
				if value.Rows != 2 || value.SHA256 == "" {
					t.Fatal(value)
				}
			default:
				t.Fatalf("unexpected result %T", val)
			}
		})
	}
	check(t, os.Chmod(path, 0600))
	check(t, os.WriteFile(path, []byte("corrupt"), 0600))
	if _, err := Export(root, "", "join_portals", b, filepath.Join(t.TempDir(), "bad.zip")); err == nil {
		t.Fatal("accepted corrupt dependency")
	}
}

func TestNoDynamicReplay(t *testing.T) {
	root, b, _ := fixture(t)
	for _, tool := range []string{"capture_gtfs", "prepare_dataset", "query_portal", "capture_portal", "acquire_source", "capture_archive", "capture_newspaper", "import_newspaper", "index_newspapers", "search_ahcb", "search_uab_press", "fetch_uab_press", "import_uab_press", "import_history_reference", "search_datasets", "other"} {
		if _, err := run(root, "", tool, b); err == nil {
			t.Fatal(tool)
		}
	}
	for _, q := range []string{`{"limit":1,"limit":1}`, strings.Repeat("x", 4097), `{} {}`} {
		if _, err := run(root, "", "join_portals", []byte(q)); err == nil {
			t.Fatal("accepted malformed request")
		}
	}
}

// Rebuild a structurally valid archive with an independently recomputed
// outer digest. Internal validation must still fail with no installed files.
func TestReplayTampering(t *testing.T) {
	root, b, _ := fixture(t)
	path := filepath.Join(t.TempDir(), "valid.zip")
	_, err := Export(root, "", "join_portals", b, path)
	check(t, err)
	z, err := zip.OpenReader(path)
	check(t, err)
	defer z.Close()
	members := map[string][]byte{}
	for _, f := range z.File {
		r, err := f.Open()
		check(t, err)
		body, err := io.ReadAll(r)
		check(t, err)
		check(t, r.Close())
		members[f.Name] = body
	}
	for _, kind := range []string{"path", "response", "source", "duplicate", "extra", "missing", "version", "online", "pin", "irrelevant"} {
		t.Run(kind, func(t *testing.T) {
			var m manifest
			check(t, json.Unmarshal(members["replay.json"], &m))
			request := members["request.json"]
			response := members["result.json"]
			switch kind {
			case "response":
				response = []byte(`{"total_pairs":999}`)
				m.ResponseSHA256 = snapshot.Hash(response)
			case "version":
				m.Version = "0.0.0"
			case "online":
				m.Tool = "query_portal"
			case "path":
				m.Files[0].Path = "../outside"
			case "duplicate":
				m.Files[1] = m.Files[0]
			case "irrelevant":
				data := []byte("extra")
				extra := file{Path: "portal-pages/" + snapshot.Hash(data) + ".json", Digest: snapshot.Hash(data)}
				m.Files = append(m.Files, extra)
				members["store/"+extra.Path] = data
				m.Dependencies++
			}
			var buf bytes.Buffer
			w := zip.NewWriter(&buf)
			add := func(name string, b []byte) {
				dst, err := w.Create(name)
				check(t, err)
				_, err = dst.Write(b)
				check(t, err)
			}
			header, err := json.Marshal(m)
			check(t, err)
			add("replay.json", header)
			add("request.json", request)
			add("result.json", response)
			for i, item := range m.Files {
				name := "store/" + item.Path
				body := members[name]
				if i == 0 && kind == "source" {
					body = []byte("changed")
				}
				if i == 0 && kind == "missing" {
					continue
				}
				add(name, body)
			}
			if kind == "extra" {
				add("unexpected", nil)
			}
			check(t, w.Close())
			dir := t.TempDir()
			archive := filepath.Join(dir, "bad.zip")
			dest := filepath.Join(dir, "new")
			check(t, os.WriteFile(archive, buf.Bytes(), 0600))
			pin := snapshot.Hash(buf.Bytes())
			if kind == "pin" {
				pin = strings.Repeat("0", 64)
			}
			if _, err := Restore(dest, archive, pin); err == nil {
				t.Fatal("accepted altered replay")
			}
			entries, err := os.ReadDir(dir)
			check(t, err)
			if len(entries) != 1 {
				t.Fatal("partial store or path escape", entries)
			}
		})
	}
}
