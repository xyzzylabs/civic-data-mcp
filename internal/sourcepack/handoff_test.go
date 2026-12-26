package sourcepack

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/version"
)

func TestHandoffIntegrity(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	a := archive(t, root)
	out, err := build(ctx, root, Request{Images: map[string]string{"view": a.ID}})
	check(t, err)
	raw := encoded(t, Lookup{ID: out.ID})
	dir := filepath.Join(t.TempDir(), "pair")
	run := func(dir string, b []byte) (Handoff, error) { return ExportHandoff(ctx, root, dir, bytes.NewReader(b)) }
	receipt, err := run(dir, raw)
	check(t, err)
	file := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, name))
		check(t, err)
		return b
	}
	if receipt.Version != version.Version || receipt.Schema != "civic-source-handoff/v1" || receipt.Package != out.ID || receipt.SHA != snapshot.Hash(file("manifest.json")) || !strings.HasSuffix(receipt.Verified, "Z") {
		t.Fatal(receipt)
	}
	_, err = time.Parse(time.RFC3339, receipt.Verified)
	check(t, err)
	var fields map[string]string
	b := file("receipt.json")
	check(t, json.Unmarshal(b, &fields))
	if len(fields) != 5 || !bytes.Equal(bytes.TrimSpace(b), encoded(t, receipt)) {
		t.Fatal("wrong receipt")
	}
	_, err = run(dir, raw)
	want(t, err, "store_error")
	for _, bad := range [][]byte{[]byte(`{"package_id":"invalid"}`), []byte(`{"package_id":"bad","package_id":"` + out.ID + `"}`), encoded(t, Lookup{ID: strings.Repeat("a", 64)})} {
		path := filepath.Join(t.TempDir(), "bad")
		if _, err = run(path, bad); err == nil {
			t.Fatal("bad digest accepted")
		}
		if _, err = os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("bad pin wrote output")
		}
	}
	z := filepath.Join(root, out.Path)
	damaged, err := os.ReadFile(z)
	check(t, err)
	damaged[len(damaged)/2] ^= 1
	check(t, os.Chmod(z, 0600))
	check(t, os.WriteFile(z, damaged, 0600))
	path := filepath.Join(t.TempDir(), "changed")
	_, err = run(path, raw)
	want(t, err, "digest_mismatch")
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("changed package wrote output")
	}
	_, err = manifestBytes(root, out)
	want(t, err, "digest_mismatch")
}
