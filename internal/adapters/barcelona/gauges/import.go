package gauges

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

// Import uses the same content-addressed, registered table editions as civic.
// Each immutable input can be reused. Issue the pair only after the join passes.
func Import(ctx context.Context, root, manifest, dir, month string) (Result, error) {
	t, err := time.Parse("2006-01", month)
	if err != nil || root == "" || manifest == "" || dir == "" {
		return Result{}, fail("invalid_request", "expected -store, -manifest, -dir and -month YYYY-MM")
	}
	load := func(suffix string, maxBytes int64) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		name := t.Format("2006") + "_aforament_" + suffix + ".csv"
		adapter, ok := tabular.Adapter(name)
		if !ok {
			return "", fail("unsupported_edition", "unregistered Barcelona gauge edition")
		}
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return "", fail("missing_file", "expected local gauge CSV")
		}
		if info.Size() > maxBytes {
			return "", fail("budget_exceeded", "gauge CSV exceeds size limit")
		}
		s, err := snapshot.Import(filepath.Join(root, "gauges"), manifest, path, "", adapter)
		return s.ID, err
	}
	sites, err := load("descripcio", maxInventoryBytes)
	if err != nil {
		return Result{}, err
	}
	values, err := load("detall_valor", maxProfileBytes)
	if err != nil {
		return Result{}, err
	}
	return Read(ctx, root, Request{InventoryID: sites, ProfileID: values, Month: month, Limit: 4})
}
