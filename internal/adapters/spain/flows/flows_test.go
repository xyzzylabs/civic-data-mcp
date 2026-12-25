package flows

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const row = "20240401|00|0801901|0801902|0.5-2|casa|frecuente|no|no|08|10-15|NA|NA|1.001|1.002"
const cross = crossHeader + "\n0801901001|0801901|08019|0801901|08019|GAU Barcelona\n0801902001|0801902|08019|0801902|08019|GAU Barcelona\n0801903001|0801903|08019|0801903|08019|GAU Barcelona\n"

func writeFile(t *testing.T, name string, b []byte) {
	t.Helper()
	if err := os.WriteFile(name, b, 0600); err != nil {
		t.Fatal(err)
	}
}
func fixture(t *testing.T, partial bool, change func(map[string][]byte)) (string, string, Manifest) {
	t.Helper()
	dir := t.TempDir()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	rows := []string{tripHeader, row, strings.Replace(row, "1.001|1.002", "0.1|1.1", 1), strings.Replace(strings.Replace(row, "1.001|1.002", "0|0", 1), "|00|", "|01|", 1), strings.Replace(row, "0801901", "08020_AM", 1)}
	_, _ = io.WriteString(w, strings.Join(rows, "\r\n"))
	if partial {
		_, _ = io.WriteString(w, "\r\n2024")
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	size := b.Len()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data := b.Bytes()
	if partial {
		data = data[:size]
	}
	files := map[string][]byte{
		"trips": data, "crosswalk.csv": []byte(cross), "names.csv": []byte("ID|name\n0801901|One\n0801902|Two\n0801903|Three\n"), "discarded.csv": []byte("fecha|zona\n20240401|0801903\n"),
	}
	if change != nil {
		change(files)
	}
	m := Manifest{Synthetic: true, Date: "2024-04-01", AccessDate: "2024-06-28", Municipality: "08019"}
	if partial {
		m.Trips.ObjectBytes = int64(b.Len())
	}
	for i, f := range m.files() {
		v := files[f.name]
		if i == 0 {
			v = files["trips"]
		}
		p := []*Artifact{&m.Trips, &m.Crosswalk, &m.Names, &m.Discarded}[i]
		p.URL = base + f.key
		p.Bytes = int64(len(v))
		if p.ObjectBytes == 0 {
			p.ObjectBytes = p.Bytes
		}
		p.ETag = strings.Repeat("a", 32)
		p.Modified = "2024-06-27T00:00:00Z"
		p.SHA256 = snapshot.Hash(v)
		writeFile(t, filepath.Join(dir, f.name), v)
	}
	path := filepath.Join(dir, "inputs.json")
	data, _ = json.Marshal(m)
	writeFile(t, path, data)
	return dir, path, m
}

func TestWeightsMissingAndExclusions(t *testing.T) {
	for _, partial := range []bool{false, true} {
		dir, pins, _ := fixture(t, partial, nil)
		root := t.TempDir()
		v, err := Import(t.Context(), root, pins, dir)
		if err != nil {
			t.Fatal(err)
		}
		repeat, err := Import(t.Context(), root, pins, dir)
		if err != nil || !reflect.DeepEqual(repeat, v) {
			t.Fatal("reimport", err)
		}
		if partial != v.Partial || v.Selection != (Selection{216, 2, 120, 94, 3}) || v.Audit.Withheld != 3 || v.Audit.CompleteRows != 4 || v.Audit.Inside != 3 || v.Next != 1 || v.Evidence.Attribution != "Synthetic fixture" {
			t.Fatalf("incorrect audit %+v", v)
		}
		if partial && (v.Audit.TailBytes != 4 || v.Evidence.Range == "") {
			t.Fatal(v.Audit)
		}
		q := v.Evidence.Query
		q.Limit = 3
		q.Origin = "0801901"
		q.Destination = "0801902"
		got, err := Read(t.Context(), root, q)
		if err != nil {
			t.Fatal(err)
		}
		statuses := []string{"reported", "unreported"}
		if partial {
			statuses = []string{"partial", "absent_in_prefix"}
		}
		a, z, gap := got.Rows[0], got.Rows[1], got.Rows[2]
		if a.Trips != "1.101" || a.KM != "2.102" || a.Rows != 2 || a.Status != statuses[0] || z.Trips != "0.000" || z.Period != "01" || gap.Trips != "" || gap.Status != statuses[1] || got.Next != 3 {
			t.Fatal(got.Rows)
		}
		q.Destination = "0801903"
		q.Period = "00"
		got, err = Read(t.Context(), root, q)
		if err != nil || len(got.Rows) != 1 || got.Rows[0].Status != "excluded_zone" || got.Rows[0].KM != "" || got.Next != 0 {
			t.Fatal(got, err)
		}
		q.Offset = 1
		if _, err = Read(t.Context(), root, q); err == nil {
			t.Fatal("accepted out-of-range offset")
		}
		q = v.Evidence.Query
		q.Origin = "00000"
		if _, err = Read(t.Context(), root, q); err == nil {
			t.Fatal("unknown district")
		}
		q.Period = "24"
		if _, err = Read(t.Context(), root, q); err == nil {
			t.Fatal("invalid hour")
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err = Read(ctx, root, v.Evidence.Query); !errors.Is(err, context.Canceled) {
			t.Fatal("cancellation", err)
		}
	}
}

func TestRejectMalformedAndContradictoryInputs(t *testing.T) {
	for name, change := range map[string]func(map[string][]byte){
		"corrupt CRC":       func(f map[string][]byte) { b := f["trips"]; b[len(b)-8] ^= 1 },
		"truncated full":    func(f map[string][]byte) { b := f["trips"]; f["trips"] = b[:len(b)-4] },
		"duplicate section": func(f map[string][]byte) { f["crosswalk.csv"] = []byte(cross + strings.Split(cross, "\n")[1] + "\n") },
		"shared zone": func(f map[string][]byte) {
			f["crosswalk.csv"] = []byte(cross + "0802001001|0802001|08020|0801902|08019|GAU Barcelona\n")
		},
		"quoted columns": func(f map[string][]byte) { f["discarded.csv"] = []byte("\"fecha|zona\"\n20240401\n") },
		"wrong date":     func(f map[string][]byte) { f["discarded.csv"] = []byte("fecha|zona\n20240402|0801901\n") },
		"contradiction":  func(f map[string][]byte) { f["discarded.csv"] = []byte("fecha|zona\n20240401|0801901\n") },
		"missing name":   func(f map[string][]byte) { f["names.csv"] = []byte("ID|name\n0801901|One\n") },
	} {
		t.Run(name, func(t *testing.T) {
			dir, pins, _ := fixture(t, false, change)
			if _, err := Import(t.Context(), t.TempDir(), pins, dir); err == nil {
				t.Fatal("accepted invalid source")
			}
		})
	}
	for _, badRow := range []string{"bad", strings.Repeat("x", 5000), strings.Replace(row, "|00|", "|24|", 1), strings.Replace(row, "0801901", "0801901 ", 1), strings.Replace(row, "1.001", "nan", 1), strings.Replace(row, "0401", "0402", 1)} {
		dir, pins, _ := fixture(t, false, func(f map[string][]byte) {
			var b bytes.Buffer
			w := gzip.NewWriter(&b)
			_, _ = io.WriteString(w, tripHeader+"\n"+badRow+"\n")
			w.Close()
			f["trips"] = b.Bytes()
		})
		if _, err := Import(t.Context(), t.TempDir(), pins, dir); err == nil {
			t.Fatal("accepted invalid trip")
		}
	}
	for _, v := range []string{"-1", "1.0001", "2e1", "NaN", "1.", "1,1", ".2", "100000000"} {
		if _, ok := milli([]byte(v)); ok {
			t.Fatal(v)
		}
	}
}
func TestRawAndIndexIntegrity(t *testing.T) {
	dir, path, m := fixture(t, true, nil)
	root := t.TempDir()
	v, err := Import(t.Context(), root, path, dir)
	if err != nil {
		t.Fatal(err)
	}
	q := v.Evidence.Query
	for _, name := range []string{"index.json", "trips.csv.gz.prefix", "crosswalk.csv", "discarded.csv", "names.csv"} {
		p := filepath.Join(root, "flows", q.SnapshotID, name)
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		data[0] ^= 1
		writeFile(t, p, data)
		if _, err = Read(t.Context(), root, q); err == nil || !strings.Contains(err.Error(), "digest_mismatch") {
			t.Fatal(name, err)
		}
		data[0] ^= 1
		writeFile(t, p, data)
	}
	if _, err = Import(t.Context(), root, path, ""); err == nil {
		t.Fatal("network allowed for synthetic fixture")
	}
	writeFile(t, filepath.Join(dir, "names.csv"), []byte("changed"))
	if _, err = Import(t.Context(), root, path, dir); err == nil {
		t.Fatal("accepted modified source")
	}
	raw, _ := json.Marshal(m)
	writeFile(t, path, append([]byte(`{"date":"2024-04-01",`), raw[1:]...))
	if _, err = parseManifest(path); err == nil {
		t.Fatal("duplicate key")
	}
	m.Trips.Bytes = maxPrefix + 1
	m.Trips.ObjectBytes = maxPrefix + 2
	if m.validate() == nil {
		t.Fatal("oversized prefix")
	}
	m.Trips.Bytes = 1
	m.Crosswalk.URL += "?other"
	if m.validate() == nil {
		t.Fatal("unexpected URL")
	}
}

// A fake transport exercises the HTTP contract without any network.
type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestFetchRejectsIgnoredRangesAndRevisionChanges(t *testing.T) {
	_, _, m := fixture(t, true, nil)
	p := m.Trips
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	for _, problem := range []string{"", "no range", "wrong range", "stale", "redirect", "oversized"} {
		http.DefaultTransport = roundTrip(func(req *http.Request) (*http.Response, error) {
			if req.Header.Get("Range") == "" || req.Header.Get("If-Match") == "" {
				t.Fatal("unconditional fetch")
			}
			r := &http.Response{StatusCode: 206, ContentLength: p.Bytes, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}
			r.Header.Set("Last-Modified", "Thu, 27 Jun 2024 00:00:00 GMT")
			r.Header.Set("ETag", req.Header.Get("If-Match"))
			r.Header.Set("Content-Range", p.byteRange())
			switch problem {
			case "no range":
				r.StatusCode = 200
			case "wrong range":
				r.Header.Set("Content-Range", "bytes 0-1/4")
			case "stale":
				r.Header.Set("ETag", "other")
			case "redirect":
				r.StatusCode = 302
				r.Header.Set("Location", "https://invalid.example/")
			case "oversized":
				r.ContentLength++
			}
			return r, nil
		})
		body, err := fetch(t.Context(), p)
		if body != nil {
			body.Close()
		}
		if (err == nil) != (problem == "") {
			t.Fatal(problem, err)
		}
	}
}
