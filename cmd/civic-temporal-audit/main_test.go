package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

func TestReplay(t *testing.T) {
	read := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	args := []string{"-roster", "testdata/roster.txt", "-start", "10000", "-end", "12700", "-bin-seconds", "900", "-max-age-seconds", "900"}
	var out bytes.Buffer
	if err := run(args, bytes.NewReader(read("rows.txt")), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), read("expected.json")) {
		t.Errorf("unexpected replay\n%s", out.Bytes())
	}
	out.Reset()
	if err := run(args, strings.NewReader("id,snapshot_unix,device_unix,in_service\nA,broken,,1\n"), &out, io.Discard); err == nil || out.Len() != 0 {
		t.Fatal("bad snapshot produced a report")
	}
	if err := run(args[:len(args)-2], bytes.NewReader(read("rows.txt")), &out, io.Discard); err == nil || out.Len() != 0 {
		t.Fatal("implicit cutoff")
	}
}
