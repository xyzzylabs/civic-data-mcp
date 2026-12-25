package flows

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Replay the pinned day through the operator HTTP path without transferring
// the national archive twice. The transport always serves local files.
func TestMITMSDayTransportReplay(t *testing.T) {
	store := os.Getenv("CIVIC_MITMS_DAY_STORE")
	if store == "" {
		t.Skip("requires the complete 1 April 2024 MITMS development snapshot")
	}
	const id = "5866a20497ee30f840195f4de1fa4a92694945bfaafef4f8316e1eec8f4cd231"
	pins := filepath.Join("..", "..", "..", "..", "examples", "flows", "full-inputs.json")
	m, err := parseManifest(pins)
	if err != nil {
		t.Fatal(err)
	}
	files := m.files()
	calls := 0
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	http.DefaultTransport = roundTrip(func(req *http.Request) (*http.Response, error) {
		if calls >= len(files) {
			t.Fatal("unexpected extra request")
		}
		part := files[len(files)-1-calls]
		calls++
		if req.URL.String() != part.pin.URL || req.Header.Get("Range") != "" || req.Header.Get("If-Match") != `"`+part.pin.ETag+`"` {
			t.Fatal("wrong daily request")
		}
		file, err := os.Open(filepath.Join(store, "flows", id, part.name))
		if err != nil {
			return nil, err
		}
		updated, _ := time.Parse(time.RFC3339, part.pin.Modified)
		h := make(http.Header)
		h.Set("ETag", req.Header.Get("If-Match"))
		h.Set("Last-Modified", updated.UTC().Format(http.TimeFormat))
		return &http.Response{StatusCode: 200, ContentLength: part.pin.Bytes, Header: h, Body: file}, nil
	})
	result, err := FetchDay(t.Context(), t.TempDir(), pins)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 4 || result.Evidence.Query.SnapshotID != id || result.Partial || result.Reported == nil || *result.Reported != (ReportedTotals{"2700885.214", "4734371.310"}) {
		t.Fatal("full transport replay did not reproduce the verified snapshot")
	}
}
