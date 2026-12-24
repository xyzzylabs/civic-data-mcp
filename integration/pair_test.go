package integration_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/window"
)

// This test needs a host which can start child processes under macOS profiles.
// Never skip the profile inside the real launcher.
func TestSandboxPair(t *testing.T) {
	if os.Getenv("CIVIC_PAIR_ISOLATION") != "1" {
		t.Skip("set CIVIC_PAIR_ISOLATION=1 on a macOS host with sandbox-exec")
	}
	exe := filepath.Join(os.Getenv("CIVIC_BIN"), "civic-pair")
	root := t.TempDir()
	dir := filepath.Join(root, "view")
	check(t, os.Mkdir(dir, 0700))
	const secret = "venue-canary https://private.invalid/2025-11-01 device-713"
	check(t, os.WriteFile(filepath.Join(root, "mapping.json"), []byte(secret), 0600))
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	_, err := writer.Write(make([]byte, window.Width*2))
	check(t, err)
	check(t, writer.Close())
	file := filepath.Join(dir, window.Filename(0))
	check(t, os.WriteFile(file, compressed.Bytes(), 0600))
	index := window.Index{Schema: window.Schema,
		Cells:  []window.Cell{{ID: strings.Repeat("a", 24)}},
		Times:  []window.Tick{{ID: strings.Repeat("b", 24), Weekday: 7, Hour: 2}, {ID: strings.Repeat("c", 24), Weekday: 7, Hour: 2, Fold: 1}},
		Blocks: []string{window.Hash(compressed.Bytes())}}
	raw, e := json.Marshal(index)
	check(t, e)
	check(t, os.WriteFile(filepath.Join(dir, "index.json"), raw, 0600))
	run := func(pin string, allow bool) []byte {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, dir, pin)
		cmd.Env = append(os.Environ(), "CANARY="+secret)
		var log bytes.Buffer
		cmd.Stderr = &log
		out, e := cmd.Output()
		if ctx.Err() != nil || allow != (e == nil) || !allow && len(out) != 0 || allow && log.Len() != 0 {
			t.Fatal("unexpected paired status", e, log.String())
		}
		for _, s := range []string{"venue-canary", "https:", "2025-11-01", "device-713", root, pin} {
			if bytes.Contains(out, []byte(s)) || strings.Contains(log.String(), s) {
				t.Fatal("unapproved field in receipt or diagnostics")
			}
		}
		return out
	}
	pin := window.Hash(raw)
	out := run(pin, true)
	var receipt object
	check(t, json.Unmarshal(out, &receipt))
	if receipt["rows"] != 2.0 || receipt["empty"] != 2.0 || receipt["both_usable"] != 0.0 {
		t.Fatal("incorrect synthetic receipt")
	}
	run(strings.Repeat("0", 64), false)
	canary := filepath.Join(dir, "unapproved")
	check(t, os.WriteFile(canary, []byte(secret), 0600))
	run(pin, false)
	check(t, os.Remove(canary))
	check(t, os.WriteFile(file, []byte(secret), 0600))
	run(pin, false)
}
