package window

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestPinnedBytes(t *testing.T) {
	dir := t.TempDir()
	var encoded bytes.Buffer
	z := gzip.NewWriter(&encoded)
	z.Write(make([]byte, Width))
	z.Close()
	path := filepath.Join(dir, Filename(0))
	if os.WriteFile(path, encoded.Bytes(), 0600) != nil {
		t.Fatal("fixture")
	}
	original := Reader{root: dir, idx: Index{Cells: make([]Cell, 1), Times: make([]Tick, 1), Blocks: []string{Hash(encoded.Bytes())}}}
	copy, e := original.Pinned()
	if e != nil {
		t.Fatal(e)
	}
	if os.WriteFile(path, []byte("altered"), 0600) != nil {
		t.Fatal("fixture")
	}
	if _, e = original.Pinned(); e == nil {
		t.Fatal("corrupt bytes pinned")
	}
	if n, b, e := copy.Verify(); e != nil || n != 1 || b != 0 {
		t.Fatal("pinned record changed")
	}
	original.idx.Cells = make([]Cell, 4000)
	original.idx.Times = make([]Tick, 501)
	if _, e = original.Pinned(); e == nil {
		t.Fatal("unbounded read")
	}
}
