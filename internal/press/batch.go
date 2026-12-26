package press

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/pressocr"
)

// Fetch and extraction are intentionally separate operator actions. MCP
// search can never write a PDF, launch a converter or accept a local path.
type UABBatch struct {
	Issues     []UABIssue `json:"issues"`
	AccessDate string     `json:"access_date,omitempty"`
}
type UABImports struct {
	Receipts []Receipt `json:"receipts"`
	Pages    int       `json:"pages"`
}

const batchBytes = 32 << 20

func batchInput(in io.Reader, offline bool) (UABBatch, error) {
	var q UABBatch
	b, err := io.ReadAll(io.LimitReader(in, 32769))
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err != nil || len(b) > 32768 || !jsoncheck.UniqueJSON(b) || d.Decode(&q) != nil || len(q.Issues) == 0 || len(q.Issues) > 12 {
		return q, invalid("expected 1 to 12 complete search_uab_press rows in issues")
	}
	if offline && (!day(q.AccessDate) || q.AccessDate > time.Now().UTC().Format(time.DateOnly)) || !offline && q.AccessDate != "" {
		return q, invalid("provide the PDF access_date only for offline import")
	}
	seen := map[string]bool{}
	for _, i := range q.Issues {
		item, ok := parseUABIssue(i.File, i.SHA256)
		if !ok || item != i || seen[i.File] || offline && q.AccessDate < i.IssueDate {
			return q, invalid("expected distinct, unchanged UAB issue rows")
		}
		seen[i.File] = true
	}
	return q, nil
}

func checkPDF(b []byte, item UABIssue, remaining int) error {
	if len(b) > remaining {
		return budget("UAB batch exceeds 32 MiB")
	}
	if snapshot.Hash(b) != item.SHA256 {
		return fail("digest_mismatch", "UAB PDF differs from the selected SHA-256")
	}
	if !bytes.HasPrefix(b, []byte("%PDF-")) {
		return fail("invalid_capture", "expected a UAB PDF")
	}
	return nil
}

func FetchUAB(ctx context.Context, dir string, in io.Reader) (UABBatch, error) {
	return fetchUAB(ctx, dir, in, readUAB)
}

func fetchUAB(ctx context.Context, dir string, in io.Reader, read reader) (UABBatch, error) {
	var zero UABBatch
	q, err := batchInput(in, false)
	if err != nil {
		return zero, err
	}
	problem := fail("store_error", "use a new UAB output directory under an existing parent")
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		return zero, problem
	}
	remaining := batchBytes
	var data [][]byte
	for _, item := range q.Issues {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		if remaining == 0 {
			return zero, budget("UAB batch exceeds 32 MiB")
		}
		b, err := read(ctx, item.SourceURL, int64(remaining))
		if err != nil {
			return zero, err
		}
		if err := checkPDF(b, item, remaining); err != nil {
			return zero, err
		}
		data = append(data, b)
		remaining -= len(b)
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return zero, problem
	}
	for j, item := range q.Issues {
		f, err := os.OpenFile(filepath.Join(dir, item.File), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return zero, problem
		}
		_, err = f.Write(data[j])
		if cerr := f.Close(); err != nil || cerr != nil {
			return zero, problem
		}
	}
	q.AccessDate = time.Now().UTC().Format(time.DateOnly)
	return q, nil
}

func ImportUAB(ctx context.Context, root, dir string, in io.Reader) (UABImports, error) {
	var out UABImports
	q, err := batchInput(in, true)
	if err != nil {
		return out, err
	}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return out, invalid("expected a local UAB directory")
	}
	remaining := batchBytes
	var data [][]byte
	// Verify the whole selection before starting the first converter.
	for _, item := range q.Issues {
		b, err := readRegular(filepath.Join(dir, item.File), remaining)
		if err != nil {
			return out, err
		}
		if err := checkPDF(b, item, remaining); err != nil {
			return out, err
		}
		data = append(data, b)
		remaining -= len(b)
	}
	var prepared []edition
	for j, item := range q.Issues {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		res, err := pressocr.WholePDFText(ctx, data[j])
		if err != nil {
			return out, err
		}
		src := Source{Newspaper: item.Newspaper, IssueDate: item.IssueDate, Edition: item.Edition, SourceURL: item.SourceURL, RecordURL: item.RecordURL, AccessDate: q.AccessDate, SHA256: item.SHA256}
		e := edition{Schema: version, Source: src, Origin: "local_import", Engine: res.Engine, Version: res.Version, FirstPage: 1, Bytes: len(data[j])}
		for _, p := range res.Pages {
			e.Pages = append(e.Pages, Page{Number: p.Number, Text: p.Text})
		}
		if err := e.validate(); err != nil {
			return out, err
		}
		prepared = append(prepared, e)
	}
	for _, e := range prepared {
		rec, err := save(ctx, root, e)
		if err != nil {
			return out, err
		}
		out.Receipts = append(out.Receipts, rec)
		out.Pages += len(e.Pages)
	}
	return out, nil
}
