package pressocr

import (
	"crypto/sha256"
	"os"
	"strings"
	"testing"
)

// Optional operator-supplied local metadata checks. Never fetch a file or
// emit recognized text in logs. The caller chooses a public page and token.
func TestLocalPage(t *testing.T) {
	input := os.Getenv("CIVIC_OCR_PAGE")
	if input == "" {
		t.Skip("no local page supplied")
	}
	data, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{Engine: os.Getenv("CIVIC_OCR_ENGINE"), Language: os.Getenv("CIVIC_OCR_LANGUAGE")}
	r, err := Extract(t.Context(), data, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Pages) != 1 || r.Pages[0].Number != 1 || r.Pages[0].Text == "" || r.Engine != opts.Engine || r.Version == "" {
		t.Fatal("missing content or provenance")
	}
	page := r.Pages[0].Text
	t.Logf("engine=%s version=%q language=%q input_sha256=%x output_bytes=%d text_sha256=%x", r.Engine, r.Version, r.Language, sha256.Sum256(data), len(page), sha256.Sum256([]byte(page)))
	if want := os.Getenv("CIVIC_OCR_TOKEN"); want != "" && !strings.Contains(strings.ToLower(page), strings.ToLower(want)) {
		t.Error("expected token missing")
	}
}
