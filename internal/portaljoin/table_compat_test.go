package portaljoin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
)

func TestTableAggregateWireParity(t *testing.T) {
	root := t.TempDir()
	a := installCSV(t, root, "parts", "key,name,hidden\n01,A,x\n02,B,y", "key", "name")
	b := installCSV(t, root, "parts", "name,key\nA,03", "key", "name")
	for _, q := range []AggregateRequest{{TableID: a.ID}, {TableIDs: []string{a.ID, b.ID}, GroupBy: []string{"name"}}} {
		old, err := Aggregate(t.Context(), root, q)
		if err != nil {
			t.Fatal(err)
		}
		current, err := tables.Aggregate(t.Context(), root, q)
		if err != nil {
			t.Fatal(err)
		}
		wire := func(v any) string {
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
		if wire(old) != wire(current) {
			t.Fatal(old, current)
		}
	}
}

// Verify that 0.30 table pins and aggregate receipts replay in the small
// engine without importing any portal or municipal catalog alongside them.
func TestTableAggregateArchivedReceipts(t *testing.T) {
	dir := os.Getenv("CIVIC_MATRIX_QA")
	if dir == "" {
		t.Skip("set CIVIC_MATRIX_QA to the local Parquet audit")
	}
	root := filepath.Join(dir, "store")
	for _, name := range []string{"05-aggregate.json", "10-aggregate.json"} {
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			var expected tables.AggregateResult
			if err = json.Unmarshal(b, &expected); err != nil {
				t.Fatal(err)
			}
			got, err := tables.Aggregate(t.Context(), root, expected.Request)
			if err != nil || !reflect.DeepEqual(got, expected) {
				t.Fatal(err, got.ResultSHA256, expected.ResultSHA256)
			}
			page, err := tables.Read(t.Context(), root, tables.ReadRequest{TableID: got.Request.TableID, Offset: got.Scope.Rows - 1, Limit: 1})
			if err != nil || len(page.Rows) != 1 || page.NextOffset != nil || page.TotalRows != got.Scope.Rows || page.Pin.SHA256 != got.Scope.Table.Pin.SHA256 {
				t.Fatal(err, page.ResultSHA256)
			}
			t.Logf("%d rows, aggregate %s, final page %s", got.Scope.Rows, got.ResultSHA256, page.ResultSHA256)
		})
	}
}
