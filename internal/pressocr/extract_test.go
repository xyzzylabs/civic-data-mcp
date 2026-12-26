package pressocr

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func expectCode(t *testing.T, err error, want string) {
	t.Helper()
	var e *snapshot.Error
	if !errors.As(err, &e) || e.Code != want {
		t.Fatalf("expected %s, got %v", want, err)
	}
	if strings.Contains(e.Message, "private") {
		t.Fatal("converter diagnostics leaked")
	}
}

func imagePage(t *testing.T, width int, jpg bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	src := image.NewGray(image.Rect(0, 0, width, 4))
	var err error
	if jpg {
		err = jpeg.Encode(&buf, src, nil)
	} else {
		err = png.Encode(&buf, src)
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestRejectInvalidInputsBeforeStartup(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, o := range []Options{
		{Engine: "ps"}, {Engine: "pdftotext"}, {Engine: "pdftext", Language: "eng"},
		{Engine: "tesseract", Language: "--help"}, {Engine: "tesseract", Language: "../configs"},
		{Engine: "tesseract", Language: "eng+eng"}, {Engine: "tesseract", Language: "eng+spa+cat+deu+ita"},
		{Engine: "vision", Language: "en-US\n"}, {Engine: "vision", Language: "en-US+cat"},
		{Engine: "vision", FirstPage: -1}, {Engine: "vision", FirstPage: 2, LastPage: 1},
		{Engine: "vision", FirstPage: 1, LastPage: 11}, {Engine: "vision", FirstPage: 10001},
	} {
		_, err := Extract(t.Context(), []byte("%PDF-1.6"), o)
		expectCode(t, err, "invalid_request")
	}
	for _, b := range [][]byte{nil, []byte("path/to/image"), []byte("\xff\xd8"), imagePage(t, 3, false)[:42]} {
		_, err := Extract(t.Context(), b, Options{Engine: "vision"})
		expectCode(t, err, "unsupported_format")
	}
	_, err := Extract(t.Context(), imagePage(t, maxSide+1, false), Options{Engine: "tesseract"})
	expectCode(t, err, "budget_exceeded")
	_, err = Extract(t.Context(), imagePage(t, 4, true), Options{Engine: "tesseract", LastPage: 2})
	expectCode(t, err, "invalid_request")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Extract(ctx, nil, Options{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestBoundedOutput(t *testing.T) {
	cancelled := false
	out := limitedOutput{limit: 3, cancel: func() { cancelled = true }}
	if n, err := out.Write([]byte("abc")); n != 3 || err != nil || cancelled {
		t.Fatal(n, err)
	}
	if n, err := out.Write([]byte("def")); n != 0 || !cancelled || !out.exceeded || out.buf.String() != "abc" {
		t.Fatal(n, err)
	} else {
		expectCode(t, err, "budget_exceeded")
	}
}

func localStub(t *testing.T, name, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("test double requires POSIX sh")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return dir
}

func TestPageSelectionIsAtomic(t *testing.T) {
	localStub(t, "pdftotext", `
if [ "$1" = "-v" ]; then echo "pdftotext version 1.2.3" >&2; exit 0; fi
[ "$2" = "$4" ] || exit 1
case "$2" in
  2) printf '    \n' ;;
  3) printf 'Barcelona\r\n1909\n' ;;
  4) echo 'private' >&2; exit 9 ;;
  5) printf 'private\000' ;;
  6) printf '%075000d' 1 >&2 ;;
  7) printf '%0600000d' 1 ;;
  *) exit 1 ;;
esac`)
	read := func(first, last int) (Result, error) {
		return Extract(t.Context(), []byte("%PDF-1.4"), Options{Engine: "pdftext", FirstPage: first, LastPage: last})
	}
	r, err := read(2, 3)
	if err != nil || r.Version != "1.2.3" || len(r.Pages) != 2 || r.Pages[0] != (Page{2, ""}) || r.Pages[1] != (Page{3, "Barcelona\n1909"}) {
		t.Fatal(r, err)
	}
	r, err = read(3, 0)
	if err != nil || len(r.Pages) != 1 || r.Pages[0].Number != 3 {
		t.Fatal(r, err)
	}
	for _, c := range []struct {
		first, last int
		code        string
	}{
		{2, 2, "missing_text"}, {3, 4, "extraction_failed"}, {5, 5, "extraction_failed"}, {6, 6, "budget_exceeded"}, {7, 7, "budget_exceeded"},
	} {
		r, err := read(c.first, c.last)
		expectCode(t, err, c.code)
		if len(r.Pages) > 0 {
			t.Fatal("unexpected partial result")
		}
	}
}

func TestLanguageChecks(t *testing.T) {
	localStub(t, "tesseract", `
case "$1" in
 --version) echo 'tesseract 5.3.0' ;;
 --list-langs) printf 'eng\ncat\nspa\n' ;;
 stdin)
  [ "$4" != 'cat+spa' ] || echo 'Failed loading language private' >&2
  echo 'Barcelona' ;;
 *) exit 1 ;;
esac`)
	t.Setenv("TESSDATA_PREFIX", "")
	for _, jpg := range []bool{false, true} {
		b := imagePage(t, 5, jpg)
		result, err := Extract(t.Context(), b, Options{Engine: "tesseract"})
		if err != nil || result.Language != "eng" || len(result.Pages) != 1 || result.Pages[0].Text != "Barcelona" {
			t.Fatal(result, err)
		}
		for _, lang := range []string{"cat+spa", "eng+fra"} {
			_, err = Extract(t.Context(), b, Options{Engine: "tesseract", Language: lang})
			expectCode(t, err, "missing_dependency")
		}
	}
	t.Setenv("TESSDATA_PREFIX", ".")
	_, err := Extract(t.Context(), imagePage(t, 5, false), Options{Engine: "tesseract"})
	expectCode(t, err, "invalid_request")
}

func TestToolLocationAndTimeout(t *testing.T) {
	dir := localStub(t, "pdftotext", "while :; do :; done")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, err := Extract(ctx, []byte("%PDF-1.4"), Options{Engine: "pdftext"})
	expectCode(t, err, "budget_exceeded")
	t.Chdir(dir)
	for _, path := range []string{".", dir} {
		t.Setenv("PATH", path)
		ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
		_, err := Extract(ctx, []byte("%PDF-1.4"), Options{Engine: "pdftext"})
		cancel()
		expectCode(t, err, "missing_dependency")
	}
}
