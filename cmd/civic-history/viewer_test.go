package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestHistoryViewerEscapesPublisherText(t *testing.T) {
	// Script elements terminate at a literal closing tag even in JSON mode.
	const title = "Àrees </script><script>alert('unsafe')</script> & <img onerror=alert()>\u2028"
	input := map[string]any{
		"version": "history/test",
		"datasets": []any{map[string]any{
			"history_id": "sample",
			"coverage":   map[string]any{"scope": map[string]any{"title": title}},
			"cautions":   []string{title},
		}},
	}
	report, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	// Supply literal markup to exercise escaping done by the viewer.
	report = bytes.ReplaceAll(report, []byte(`\u003c`), []byte("<"))
	report = bytes.ReplaceAll(report, []byte(`\u003e`), []byte(">"))
	var out bytes.Buffer
	if err := renderViewer(&out, report); err != nil {
		t.Fatal(err)
	}
	page := out.String()
	if strings.Count(page, "</script>") != 2 || strings.Contains(page, "<img") ||
		strings.Contains(page, "innerHTML") || !strings.Contains(page, "default-src 'none'") {
		t.Fatal("publisher markup reached the HTML context or the offline policy is missing")
	}
	_, tail, ok := strings.Cut(page, `<script id="report" type="application/json">`)
	payload, _, end := strings.Cut(tail, "</script>")
	if !ok || !end {
		t.Fatal("missing embedded JSON report")
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(payload), &decoded); err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(decoded)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(input)
	if !bytes.Equal(got, want) {
		t.Fatal("report changed during embedding")
	}
}

type failedViewerWriter struct{ err error }

func (w failedViewerWriter) Write([]byte) (int, error) { return 0, w.err }

func TestHistoryViewerErrors(t *testing.T) {
	for _, raw := range []string{"", "null", "[]", "{}", `{"datasets":1}`, `{"datasets":null}`, `{"datasets":[]} invalid`} {
		var out bytes.Buffer
		if err := renderViewer(&out, []byte(raw)); err == nil || out.Len() != 0 {
			t.Errorf("expected no output for %q", raw)
		}
	}
	failure := errors.New("write failed")
	if err := renderViewer(failedViewerWriter{failure}, []byte(`{"datasets":[]}`)); !errors.Is(err, failure) {
		t.Fatalf("write error = %v", err)
	}
}
