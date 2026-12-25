package main

import "testing"

func TestExactlyOneInputMode(t *testing.T) {
	for mask := range 8 {
		dir := ""
		if mask&1 != 0 {
			dir = "local"
		}
		if oneMode(dir, mask&2 != 0, mask&4 != 0) != (mask == 1 || mask == 2 || mask == 4) {
			t.Fatalf("unexpected CLI mode acceptance for %03b", mask)
		}
	}
}
