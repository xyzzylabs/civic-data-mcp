package portaljoin

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
)

type ExportResult struct {
	Result Result `json:"result"`
	SHA256 string `json:"ndjson_sha256"`
	Bytes  int64  `json:"bytes"`
	Rows   int    `json:"rows"`
}

// Export is only reachable via the CLI. Keep incomplete files private and
// publish with a no-replace link only after the join and all writes succeed.
func Export(ctx context.Context, root, destination string, q Request) (ExportResult, error) {
	if q.Offset != 0 {
		return ExportResult{}, invalid("export_join writes every pair. Omit offset")
	}
	if destination == "" {
		return ExportResult{}, invalid("missing output file")
	}
	failed := fail("export_error", "cannot write new output file. Use a new path in a writable directory")
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		return ExportResult{}, failed
	}
	f, err := os.CreateTemp(filepath.Dir(destination), ".pending-join-")
	if err != nil {
		return ExportResult{}, failed
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	w := bufio.NewWriterSize(io.MultiWriter(f, h), 256<<10)
	var out ExportResult
	result, err := run(ctx, root, q, func(m Match) error {
		raw, err := json.Marshal(m)
		if err != nil {
			return err
		}
		raw = append(raw, '\n')
		out.Bytes += int64(len(raw))
		out.Rows++
		if out.Bytes > 2<<30 || out.Rows > 5000000 || len(raw) > 8<<20 {
			return fail("budget_exceeded", "export exceeds five million rows, 2 GiB or 8 MiB per row")
		}
		if _, err = w.Write(raw); err != nil {
			return failed
		}
		return nil
	})
	if err != nil {
		return ExportResult{}, err
	}
	if ctx.Err() != nil {
		return ExportResult{}, ctx.Err()
	}
	if out.Rows != result.TotalPairs || w.Flush() != nil || f.Close() != nil || os.Link(f.Name(), destination) != nil {
		return ExportResult{}, failed
	}
	out.Result = result
	out.SHA256 = hex.EncodeToString(h.Sum(nil))
	return out, nil
}
