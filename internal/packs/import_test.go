package packs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestImportPinnedTable(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "store")
	pack := "../../examples/packs/local-pack.json"
	const data = `[{"code":"01","value":0,"observed":"2001-02-01"},{"code":"02","value":null,"observed":"2001-02-02"}]
`
	write := func(name, raw string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	missing := filepath.Join(dir, "other", "readings.json")
	bad := write("readings.json", data+" ")
	for _, tc := range []struct{ key, path, code string }{
		{"readings", missing, "invalid_pack"},
		{"readings", write("other.json", data), "invalid_pack"},
		{"unknown", bad, "invalid_pack"},
		{"readings", bad, "digest_mismatch"},
	} {
		var e *snapshot.Error
		if _, err := Import(root, pack, tc.key, tc.path); !errors.As(err, &e) || e.Code != tc.code {
			t.Fatal(tc, err)
		}
	}
	if list, err := snapshot.List(root); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	path := write("readings.json", data)
	got, err := Import(root, pack, "readings", path)
	if err != nil || got.Source.AccessDate != "2001-02-28" || got.Source.DeclaredMonth != "2001-02" || got.Source.Counts.Rows != 2 {
		t.Fatal(got, err)
	}
	if again, err := Import(root, pack, "readings", path); err != nil || again.ID != got.ID {
		t.Fatal(again, err)
	}
}
