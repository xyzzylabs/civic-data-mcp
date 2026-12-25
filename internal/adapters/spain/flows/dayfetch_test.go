package flows

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDayFetchRequiresExplicitMatchingPins(t *testing.T) {
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	http.DefaultTransport = roundTrip(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected network call for %s", req.URL)
		return nil, nil
	})
	root := t.TempDir()
	for _, partial := range []bool{false, true} {
		_, path, m := fixture(t, partial, nil)
		if _, err := FetchDay(t.Context(), root, path); err == nil {
			t.Fatal("synthetic capture")
		}
		m.Synthetic = false
		raw, _ := json.Marshal(m)
		writeFile(t, path, raw)
		if partial {
			if _, err := FetchDay(t.Context(), root, path); err == nil {
				t.Fatal("prefix in day mode")
			}
		} else {
			if _, err := Import(t.Context(), root, path, ""); err == nil {
				t.Fatal("day in prefix mode")
			}
			m.Discarded.Bytes--
			raw, _ = json.Marshal(m)
			writeFile(t, path, raw)
			if _, err := FetchDay(t.Context(), root, path); err == nil {
				t.Fatal("partial reference")
			}
		}
	}
}

func TestDayFetchVerifiesReferencesBeforeArchive(t *testing.T) {
	for _, tc := range []struct {
		name     string
		requests int
	}{
		{"success", 4}, {"stale reference", 1}, {"wrong date", 3}, {"wrong revision", 4},
		{"truncated", 4}, {"partial response", 4}, {"digest mismatch", 4}, {"redirect", 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, path, m := fixture(t, false, func(files map[string][]byte) {
				if tc.name == "wrong date" {
					files["discarded.csv"] = []byte("fecha|zona\n20240402|0801903\n")
				}
			})
			m.Synthetic = false
			raw, _ := json.Marshal(m)
			writeFile(t, path, raw)
			files := m.files()
			original := http.DefaultTransport
			defer func() { http.DefaultTransport = original }()
			calls := 0
			http.DefaultTransport = roundTrip(func(req *http.Request) (*http.Response, error) {
				if calls >= len(files) {
					t.Fatal("unexpected extra request")
				}
				f := files[len(files)-1-calls]
				calls++
				if req.URL.String() != f.pin.URL || req.Method != http.MethodGet || req.Header.Get("Range") != "" || req.Header.Get("If-Match") != "\""+f.pin.ETag+"\"" || req.Header.Get("Accept-Encoding") != "identity" {
					t.Fatal("unexpected day request", req)
				}
				body, err := os.ReadFile(filepath.Join(dir, f.name))
				if err != nil {
					t.Fatal(err)
				}
				r := &http.Response{StatusCode: http.StatusOK, ContentLength: f.pin.Bytes, Header: http.Header{}}
				r.Header.Set("Last-Modified", "Thu, 27 Jun 2024 00:00:00 GMT")
				r.Header.Set("ETag", req.Header.Get("If-Match"))
				if tc.name == "stale reference" {
					r.Header.Set("ETag", "changed")
				}
				if f.pin == m.Trips {
					switch tc.name {
					case "wrong revision":
						r.Header.Set("Last-Modified", "Fri, 28 Jun 2024 00:00:00 GMT")
					case "truncated":
						body = body[:len(body)-1]
					case "partial response":
						r.StatusCode = http.StatusPartialContent
					case "digest mismatch":
						body[0] ^= 1
					case "redirect":
						r.StatusCode = http.StatusFound
						r.Header.Set("Location", "https://invalid.example/")
					}
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
				return r, nil
			})
			root := t.TempDir()
			v, err := FetchDay(t.Context(), root, path)
			if calls != tc.requests {
				t.Fatalf("got %d requests, wanted %d: %v", calls, tc.requests, err)
			}
			if tc.name == "success" {
				if err != nil || v.Partial || v.Evidence.Range != "" {
					t.Fatal(v, err)
				}
				offline, err := Import(t.Context(), t.TempDir(), path, dir)
				if err != nil || !reflect.DeepEqual(v, offline) {
					t.Fatal("offline receipt mismatch", err)
				}
				return
			}
			if err == nil {
				t.Fatal("invalid source accepted")
			}
			if files, err := os.ReadDir(filepath.Join(root, "flows")); err != nil || len(files) != 0 {
				t.Fatal("partial import left behind", files, err)
			}
		})
	}
}
