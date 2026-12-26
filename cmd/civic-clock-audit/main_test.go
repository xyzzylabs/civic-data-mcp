package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

func TestClockReplay(t *testing.T) {
	args := []string{"-zone", "Europe/Madrid", "-cadence-seconds", "3600", "-max-delay-seconds", "30"}
	for _, name := range []string{"positive", "negative"} {
		raw, err := os.ReadFile("testdata/" + name + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile("testdata/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := run(args, bytes.NewReader(raw), &out, io.Discard); err != nil || !bytes.Equal(out.Bytes(), want) {
			t.Errorf("%s replay: %v\n%s", name, err, out.Bytes())
		}
	}
	for _, bad := range [][]string{args[2:], args[:4], append(args, "file"), {"-zone", "UTC", "-max-delay-seconds", "0"}} {
		var out bytes.Buffer
		if err := run(bad, strings.NewReader("id,snapshot_utc,snapshot_local,device_utc,value\n"), &out, io.Discard); err == nil || out.Len() != 0 {
			t.Fatal("accepted missing or extra arguments")
		}
	}
	var out bytes.Buffer
	if err := run(args, strings.NewReader("id,snapshot_utc,snapshot_local,device_utc,value\nprivate,,,,\n,,\n"), &out, io.Discard); err == nil || out.Len() != 0 {
		t.Fatal("partial output")
	}
}
