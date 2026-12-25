package noise

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const firstPair = "2024-01-31T23:00:00Z,2024-02-01T00:00:00+01:00,"

func checkImportError(t *testing.T, err error, code string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("want %s, got %v", code, err)
	}
}

func TestScanPresence(t *testing.T) {
	start, end, err := Month("2024-02")
	if err != nil {
		t.Fatal(err)
	}
	csv := "\ufeff" + Header + "\r\n" +
		"2024-02-29T22:59:59Z,2024-02-29T22:59:59Z,B,10\n" +
		firstPair + "B,0\n" + firstPair + "A,2.1\n" +
		"2024-01-31T23:00:13Z,2024-01-31T23:00:13Z,B,22\n" +
		firstPair + "B,5\n"
	for _, fields := range []string{",3", " NA ,2", "C,", "D,NA", "E,NaN", "F,-Inf", "G,0x1p0", "H,1_0", "I,abc"} {
		csv += firstPair + fields + "\n"
	}
	var m Manifest
	hours, err := scan(strings.NewReader(csv), &m, start, end)
	if err != nil {
		t.Fatal(err)
	}
	want := snapshot.Counts{Rows: 5, DuplicateRows: 1, MissingID: 2, MissingValue: 2, InvalidValue: 5}
	if m.Counts != want || m.Clock.Total != 14 || m.Clock.LocalZRows != 2 || m.Clock.LocalZIDs != 1 {
		t.Fatalf("counts %+v clock %+v", m.Counts, m.Clock)
	}
	if len(hours) != 29*24 || !slices.Equal(hours[0].IDs, []string{"A", "B"}) || hours[0].Counts.Rows != 4 ||
		len(hours[1].IDs) != 0 || !slices.Equal(hours[len(hours)-1].IDs, []string{"B"}) ||
		m.ObservedFirstUTC != "2024-01-31T23:00:00Z" || m.ObservedLastUTC != "2024-02-29T22:59:59Z" {
		t.Fatal("wrong observed bounds, bins or reporting IDs")
	}
}

func TestScanMadridTransitions(t *testing.T) {
	for _, tc := range []struct {
		month, rows string
		hours       int
	}{
		{"2024-03", "2024-03-31T00:59:59Z,2024-03-31T01:59:59+01:00,A,1\n" +
			"2024-03-31T01:00:00Z,2024-03-31T03:00:00+02:00,A,2", 743},
		{"2024-10", "2024-10-27T00:00:00Z,2024-10-27T02:00:00+02:00,A,1\n" +
			"2024-10-27T01:00:00Z,2024-10-27T02:00:00+01:00,A,2", 745},
	} {
		start, end, err := Month(tc.month)
		if err != nil {
			t.Fatal(err)
		}
		hours, err := scan(strings.NewReader(Header+"\n"+tc.rows), &Manifest{}, start, end)
		if err != nil {
			t.Fatal(err)
		}
		idx := slices.IndexFunc(hours, func(h Hour) bool { return h.Counts.Rows == 1 })
		if len(hours) != tc.hours || idx < 0 || idx+1 >= len(hours) || hours[idx+1].Counts.Rows != 1 {
			t.Errorf("%s: expected two adjacent occupied hours in %d bins", tc.month, tc.hours)
		}
	}
}

func TestScanRejectsPartialResults(t *testing.T) {
	start, end, err := Month("2024-02")
	if err != nil {
		t.Fatal(err)
	}
	valid := Header + "\n" + firstPair + "A,1\n"
	for _, tc := range []struct{ name, csv, code string }{
		{"wrong header", "Timestamp_UTC,value\n", "schema_changed"},
		{"empty", Header + "\n", "outside_coverage"},
		{"bad UTF-8", valid + firstPair + "\xff,9", "schema_changed"},
		{"missing column", valid + firstPair + "B", "schema_changed"},
		{"malformed clock", valid + "invalid,invalid,B,1", "schema_changed"},
		{"disagreement", valid + "2024-02-01T00:00:00Z,2024-02-01T00:00:00+01:00,B,1", "schema_changed"},
		{"illegal offset", valid + "2024-02-01T00:00:00Z,2024-02-01T01:00:00+00:60,B,1", "schema_changed"},
		{"wrong offset", valid + "2024-02-01T00:00:00Z,2024-02-01T02:00:00+02:00,B,1", "schema_changed"},
		{"before", valid + "2024-01-31T22:59:59Z,2024-01-31T22:59:59Z,B,1", "outside_coverage"},
		{"at end", valid + "2024-02-29T23:00:00Z,2024-02-29T23:00:00Z,B,1", "outside_coverage"},
		{"line limit", valid + strings.Repeat("x", 8192), "unsupported_format"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hours, err := scan(strings.NewReader(tc.csv), &Manifest{}, start, end)
			checkImportError(t, err, tc.code)
			if hours != nil {
				t.Error("returned partial result")
			}
		})
	}
}

func TestParseArchive(t *testing.T) {
	start, end, err := Month("2024-02")
	if err != nil {
		t.Fatal(err)
	}
	csv := Header + "\n" + firstPair + "A,123.4\n"
	const member = "levels.csv"
	archive := func(mode os.FileMode, names ...string) []byte {
		t.Helper()
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		for _, name := range names {
			hdr := &zip.FileHeader{Name: name, Method: zip.Store}
			hdr.SetMode(mode)
			body, err := w.CreateHeader(hdr)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := body.Write([]byte(csv)); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	good := archive(0600, member)
	corrupt := bytes.Replace(good, []byte("123.4"), []byte("123.5"), 1)
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"valid", good}, {"HTML", []byte("<html>")}, {"truncated", good[:len(good)-5]},
		{"unsafe", archive(0600, "../"+member)}, {"symlink", archive(os.ModeSymlink, member)},
		{"extra", archive(0600, member, "more.csv")}, {"bad CRC", corrupt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "input.zip")
			if err := os.WriteFile(path, tc.data, 0600); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			m := Manifest{Member: member, Bytes: int64(len(tc.data))}
			hours, err := parse(f, &m, start, end)
			if tc.name != "valid" {
				checkImportError(t, err, "unsupported_format")
				if hours != nil {
					t.Error("returned partial result")
				}
			} else if err != nil || m.CSVBytes != int64(len(csv)) || m.Counts.Rows != 1 {
				t.Fatalf("valid ZIP: bytes=%d counts=%+v err=%v", m.CSVBytes, m.Counts, err)
			}
		})
	}
}
