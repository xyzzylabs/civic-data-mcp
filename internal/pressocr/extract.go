// Package pressocr runs optional local tools for an explicit CLI import.
// Archive reads and MCP calls do not invoke OCR engines.
package pressocr

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type Options struct {
	Engine, Language    string
	FirstPage, LastPage int
}

type Result struct {
	Engine, Version, Language string
	Pages                     []Page
}

type Page struct {
	Number int
	Text   string
}

const (
	maxBytes  = 32 << 20
	maxPixels = 32_000_000
	maxSide   = 16384
	maxPage   = 512 << 10
	maxText   = 4 << 20
	maxPages  = 10
)

var (
	tessLanguage   = regexp.MustCompile(`^[a-z]{3}(?:_[A-Za-z]{2,12})?$`)
	visionLanguage = regexp.MustCompile(`^[a-z]{2,3}-[A-Z][A-Za-z]{1,3}$`)
)

// The caller cannot supply a binary, path, config file or additional flags.
func (o *Options) validate(pdf bool) error {
	if o.FirstPage == 0 {
		o.FirstPage = 1
	}
	if o.LastPage == 0 {
		o.LastPage = o.FirstPage
	}
	if o.FirstPage < 1 || o.LastPage < o.FirstPage || o.LastPage > 10000 || o.LastPage-o.FirstPage >= maxPages || !pdf && o.LastPage != 1 {
		return fail("invalid_request", "request 1 to 10 consecutive PDF pages within 1..10000, or page 1 for an image")
	}
	switch o.Engine {
	case "pdftext":
		if !pdf || o.Language != "" {
			return fail("invalid_request", "pdftext requires a PDF and no OCR language")
		}
	case "tesseract":
		if o.Language == "" {
			o.Language = "eng"
		}
		langs := strings.Split(o.Language, "+")
		if len(langs) > 4 {
			return fail("invalid_request", "expected up to four Tesseract language codes")
		}
		for i, lang := range langs {
			if !tessLanguage.MatchString(lang) || slices.Contains(langs[:i], lang) {
				return fail("invalid_request", "expected distinct local Tesseract codes such as cat+spa")
			}
		}
	case "vision":
		if o.Language == "" {
			o.Language = "en-US"
		}
		if !visionLanguage.MatchString(o.Language) {
			return fail("invalid_request", "use one installed Vision language tag such as es-ES")
		}
	default:
		return fail("invalid_request", "expected tesseract, vision or pdftext")
	}
	return nil
}

// Check dimensions before decoding. Restrict the input to the two image
// formats explicitly supported here, independent of global codec registration.
func checkImage(data []byte) error {
	bad := fail("unsupported_format", "expected a complete JPEG or PNG page, or a PDF")
	var cfg image.Config
	var err error
	isPNG := bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n"))
	switch {
	case isPNG:
		cfg, err = png.DecodeConfig(bytes.NewReader(data))
	case bytes.HasPrefix(data, []byte("\xff\xd8")):
		cfg, err = jpeg.DecodeConfig(bytes.NewReader(data))
	default:
		return bad
	}
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return bad
	}
	if cfg.Width > maxSide || cfg.Height > maxSide || cfg.Width*cfg.Height > maxPixels {
		return fail("budget_exceeded", "image exceeds 32 megapixels or 16384 pixels on one side")
	}
	if isPNG {
		_, err = png.Decode(bytes.NewReader(data))
	} else {
		_, err = jpeg.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return bad
	}
	return nil
}

// Extract preserves physical page numbers and empty pages in a non-empty
// selection. A failed page invalidates the entire selection. With no range
// the default is one page, never the entire document.
func Extract(ctx context.Context, data []byte, opts Options) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if len(data) > maxBytes {
		return Result{}, fail("budget_exceeded", "input exceeds 32 MiB")
	}
	pdf := bytes.HasPrefix(data, []byte("%PDF-"))
	if err := opts.validate(pdf); err != nil {
		return Result{}, err
	}
	if !pdf {
		if err := checkImage(data); err != nil {
			return Result{}, err
		}
	}
	dir, err := os.MkdirTemp("", "civic-press-")
	if err != nil {
		return Result{}, fail("store_error", "cannot create private converter workspace")
	}
	defer os.RemoveAll(dir)
	run := runner{dir: dir}
	name := map[string]string{"pdftext": "pdftotext", "vision": "civic-press-vision", "tesseract": "tesseract"}[opts.Engine]
	if opts.Engine == "tesseract" {
		if prefix := os.Getenv("TESSDATA_PREFIX"); prefix != "" {
			if !filepath.IsAbs(prefix) {
				return Result{}, fail("invalid_request", "TESSDATA_PREFIX must be an absolute local path")
			}
			run.tessdata = prefix
		}
	}
	engine, err := run.resolve(ctx, name)
	if err != nil {
		return Result{}, err
	}
	if opts.Language != "" {
		if err := run.checkLanguages(ctx, engine, opts.Language); err != nil {
			return Result{}, err
		}
	}
	res := Result{Engine: opts.Engine, Language: opts.Language, Version: engine.version}
	var raster tool
	if pdf && opts.Engine != "pdftext" {
		raster, err = run.resolve(ctx, "pdftoppm")
		if err != nil {
			return Result{}, err
		}
		res.Version += " + pdftoppm " + raster.version
	}
	total := 0
	for n := opts.FirstPage; n <= opts.LastPage; n++ {
		num := strconv.Itoa(n)
		input := data
		if raster.path != "" {
			input, _, err = run.command(ctx, raster, data, maxBytes, "-f", num, "-l", num, "-singlefile", "-scale-to", "3200", "-png", "-")
			if err != nil {
				return Result{}, err
			}
			if err = checkImage(input); err != nil {
				return Result{}, err
			}
		}
		var args []string
		switch opts.Engine {
		case "pdftext":
			args = []string{"-f", num, "-l", num, "-enc", "UTF-8", "-nopgbrk", "-", "-"}
		case "vision":
			args = []string{"--language", opts.Language}
		case "tesseract":
			args = []string{"stdin", "stdout", "-l", opts.Language}
		}
		b, diag, err := run.command(ctx, engine, input, maxPage, args...)
		if err != nil {
			return Result{}, err
		}
		// Tesseract can exit successfully after loading only a subset of the
		// requested models. Never claim that a fallback used every language.
		if opts.Engine == "tesseract" && (bytes.Contains(diag, []byte("Failed loading language")) || bytes.Contains(diag, []byte("Error opening data file"))) {
			return Result{}, fail("missing_dependency", "Tesseract failed to load a requested language model")
		}
		if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
			return Result{}, fail("extraction_failed", "converter output is not valid UTF-8 text")
		}
		text := strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n"))
		total += len(text)
		if total > maxText {
			return Result{}, fail("budget_exceeded", "selected text exceeds 4 MiB")
		}
		res.Pages = append(res.Pages, Page{Number: n, Text: text})
	}
	if total == 0 {
		return Result{}, fail("missing_text", "selected pages contain no extracted text")
	}
	return res, nil
}
