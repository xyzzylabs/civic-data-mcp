package resources

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// List directory names only. A matching name is not an integrity check.
func indexes(root string, q AuditQuery) (Audit, error) {
	if q.CatalogID != "" || q.DatasetID != "" || q.Query != "" || q.ChangesOnly {
		return Audit{}, invalid("filters require an index_id")
	}
	path := filepath.Join(root, folder)
	out := Audit{Version: "resource-audit/v1", Request: q, Rows: []Comparison{}, Totals: Totals{Files: map[string]int{}}, Note: "Index IDs are unverified until opened. Supply index_id to inspect a release. An operator can install a reviewed inventory using civic-index."}
	if info, err := os.Lstat(path); !os.IsNotExist(err) {
		if err != nil || !info.IsDir() {
			return Audit{}, fail("store_error", "invalid inventory directory")
		}
		dir, err := os.Open(path)
		if err != nil {
			return Audit{}, fail("store_error", "cannot open index directory")
		}
		defer dir.Close()
		entries, err := dir.ReadDir(1025)
		if err != nil && !errors.Is(err, io.EOF) || len(entries) > 1024 {
			return Audit{}, fail("store_error", "expected a readable directory with at most 1024 entries")
		}
		for _, e := range entries {
			if e.IsDir() && snapshot.DigestPattern.MatchString(e.Name()) {
				out.Indexes = append(out.Indexes, e.Name())
			}
		}
	}
	slices.Sort(out.Indexes)
	out.Total = len(out.Indexes)
	end, next, err := page(q.Offset, q.Limit, out.Total)
	if err != nil {
		return Audit{}, err
	}
	out.Next = next
	out.Indexes = out.Indexes[q.Offset:end]
	out.Digest = seal(out)
	return out, nil
}
