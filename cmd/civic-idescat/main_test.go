package main

import (
	"io"
	"testing"
)

func TestCohort(t *testing.T) {
	for _, s := range []string{"", "pmh/1", "a/11/22/mun", "a/11/22\na/11/22", "../1/2", "a/1/2?x=3"} {
		if _, err := cohort(s); err == nil {
			t.Fatal(s)
		}
	}
	ids, err := cohort("a/11/22\nb/11/22\n")
	if err != nil || len(ids) != 2 {
		t.Fatal(ids, err)
	}
	for _, entries := range [][]receipt{nil, {{"b/11/22", "id"}, {"a/11/22", "id"}}} {
		if analyze(t.Context(), io.Discard, t.TempDir(), ids, entries, nil, nil) == nil {
			t.Fatal("mismatched journal")
		}
	}
}
