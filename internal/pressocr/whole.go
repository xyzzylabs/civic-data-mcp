package pressocr

import (
	"bytes"
	"context"
	"os"
	"strings"
	"unicode/utf8"
)

// WholePDFText reads a complete, bounded text layer in one Poppler process.
// Poppler emits an explicit form feed after every page, including empty ones.
func WholePDFText(ctx context.Context, data []byte) (Result, error) {
	if !bytes.HasPrefix(data, []byte("%PDF-")) || len(data) > maxBytes {
		return Result{}, fail("invalid_request", "expected a PDF up to 32 MiB")
	}
	dir, err := os.MkdirTemp("", "civic-press-")
	if err != nil {
		return Result{}, fail("store_error", "cannot create private converter workspace")
	}
	defer os.RemoveAll(dir)
	run := runner{dir: dir}
	engine, err := run.resolve(ctx, "pdftotext")
	if err != nil {
		return Result{}, err
	}
	b, _, err := run.command(ctx, engine, data, maxText, "-enc", "UTF-8", "-", "-")
	if err != nil {
		return Result{}, err
	}
	pages, ok := bytes.CutSuffix(b, []byte{'\f'})
	if !ok || !utf8.Valid(pages) || bytes.IndexByte(pages, 0) >= 0 {
		return Result{}, fail("extraction_failed", "expected UTF-8 PDF text with page boundaries")
	}
	result := Result{Engine: "pdftext", Version: engine.version}
	for part := range bytes.SplitSeq(pages, []byte{'\f'}) {
		if len(result.Pages) >= 100 || len(part) > maxPage {
			return Result{}, fail("budget_exceeded", "PDF exceeds 100 pages or 512 KiB per page")
		}
		text := strings.TrimSpace(strings.ReplaceAll(string(part), "\r\n", "\n"))
		result.Pages = append(result.Pages, Page{Number: len(result.Pages) + 1, Text: text})
	}
	return result, nil
}
