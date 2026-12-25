package gauges

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Reference counts are from an independent CSV pass over the two pinned
// development inputs. A clean checkout needs no municipal data.
func TestApril2024GaugeReplay(t *testing.T) {
	root := os.Getenv("CIVIC_MOBILITY_STORE")
	if root == "" {
		t.Skip("set CIVIC_MOBILITY_STORE to the parent of the pinned gauges store")
	}
	query := func(name string) Request {
		t.Helper()
		var q Request
		b, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "examples", "gauges", name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(b, &q); err != nil {
			t.Fatal(err)
		}
		return q
	}
	read := func(q Request) Result {
		t.Helper()
		got, err := Read(context.Background(), root, q)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	q := query("april-2024")
	page := read(q)
	if page.Evidence.PageHash != "fdedc688768d51162c6e8766c76bd593ca0267fd6fc602dc25085ac4959bd94d" || page.Evidence.Inventory.Rows != 838 || page.Evidence.Profiles.Rows != 50280 {
		t.Fatal("unexpected April release or page hash", page.Evidence)
	}
	for kind, ref := range map[string][3]int{"bicycle": {381, 334, 235}, "traffic": {395, 345, 250}, "ring_road": {62, 61, 5}} {
		q.Type = kind
		c := read(q).Summary
		if [3]int{c.Gauges, c.WithValues, c.Unavailable} != ref || c.Numeric != 5*c.WithValues || c.Absent+c.Blank+c.Zero != 0 {
			t.Errorf("%s: %+v", kind, c)
		}
	}
	circle := read(query("circle"))
	if c := circle.Summary; c.Gauges != 53 || c.Numeric != 45 || c.Unavailable != 8 || c.Absent+c.Blank != 0 {
		t.Fatalf("circle: %+v", c)
	}
	t.Log("verified month and circle pages", page.Evidence.PageHash, circle.Evidence.PageHash)
}
