package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRequiresExplicitPublicAccess(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"-portal", "renfe", "-download"}, {"-portal", "sepe", "-sample"}, {"-portal", "sepe", "-retry"}, {"-portal", "../portal", "-online", "-download"}, {"-portal", "ine", "-download", "-online"}} {
		if err := run(t.Context(), append([]string{"-dir", dir}, args...)); err == nil {
			t.Fatal(args)
		}
	}
	items, err := os.ReadDir(dir)
	if err != nil || len(items) != 0 {
		t.Fatal(items, err)
	}
	file := filepath.Join(dir, "fixture.json")
	if writeNew(file, []byte("original")) != nil || writeNew(file, []byte("replaced")) == nil {
		t.Fatal("overwritten publisher evidence")
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "original" {
		t.Fatal(string(b), err)
	}
}
