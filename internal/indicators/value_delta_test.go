package indicators

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func addDeltaRow(t *testing.T, idx *valueIndex, key, value, note any, unit, decimal string) {
	t.Helper()
	row := map[string]any{"key": key, "value": value, "note": note}
	side := ValueSide{Decimal: decimal, Flags: []string{"note"}}
	if err := idx.add(row, Measure{Field: "value", Unit: unit}, side, []ValueKey{{Left: "key"}}, true, nil); err != nil {
		t.Fatal(err)
	}
}

func TestValueDeltaExact(t *testing.T) {
	a, b := newValueIndex("value"), newValueIndex("value")
	addDeltaRow(t, a, "large", "9007199254740992", nil, "kg", "dot")
	addDeltaRow(t, b, "large", "9007199254740993", nil, "kg", "dot")
	addDeltaRow(t, a, "fraction", "0,100", nil, "kg", "comma")
	addDeltaRow(t, b, "fraction", "0.099", nil, "kg", "dot")
	addDeltaRow(t, a, "same", "2", nil, "kg", "dot")
	addDeltaRow(t, b, "same", "0.002", nil, "t", "dot")
	got := valueDelta(a, b, 100)
	if got.Changed != 2 || got.Increased != 1 || got.Decreased != 1 || got.Compared != 3 || got.Unchanged != 1 || got.TotalChanges != 2 || len(got.Changes) != 2 || got.Partial {
		t.Fatalf("%+v", got)
	}
	for _, want := range []ValueChange{
		{KeySHA: snapshot.Hash([]byte(`["large"]`)), Kind: "changed", Previous: "9007199254740992", Current: "9007199254740993", Delta: "1"},
		{KeySHA: snapshot.Hash([]byte(`["fraction"]`)), Kind: "changed", Previous: "1/10", Current: "99/1000", Delta: "-1/1000"},
	} {
		if !slices.Contains(got.Changes, want) {
			t.Fatal(got.Changes)
		}
	}
	if reversed := valueDelta(b, a, 100); reversed.ChangesSHA == got.ChangesSHA {
		t.Fatal("direction lost")
	}
}

func TestValueDeltaAffine(t *testing.T) {
	a, b := newValueIndex("value"), newValueIndex("value")
	addDeltaRow(t, a, "temperature", "32.09", nil, "degF", "dot")
	addDeltaRow(t, b, "temperature", "0,10", nil, "degC", "comma")
	addDeltaRow(t, a, "same", "-40", nil, "degF", "dot")
	addDeltaRow(t, b, "same", "-40", nil, "degC", "comma")
	got := valueDelta(a, b, 1)
	if got.Unchanged != 1 || got.Changed != 1 || got.Increased != 1 || len(got.Changes) != 1 || got.Changes[0].Delta != "1/20" || got.Changes[0].Previous != "1/20" || got.Changes[0].Current != "1/10" {
		t.Fatalf("%+v", got)
	}
}

func TestValueDeltaPresenceAndUsability(t *testing.T) {
	a, b := newValueIndex("value"), newValueIndex("value")
	add := func(idx *valueIndex, key, value, note any) { addDeltaRow(t, idx, key, value, note, "kg", "dot") }
	add(a, "earlier", nil, nil)
	add(b, "later", "0", nil)
	add(a, "redacted", "733", "suppressed")
	add(b, "redacted", "0", nil)
	add(a, "missing", "1", nil)
	add(b, "missing", nil, nil)
	add(a, "both_invalid", "*", nil)
	add(b, "both_invalid", "-", nil)
	add(a, "common_duplicate", "1", nil)
	add(a, "common_duplicate", "1", nil)
	add(b, "common_duplicate", "0", nil)
	add(b, "later_duplicate", "0", nil)
	add(b, "later_duplicate", "1", nil)
	add(a, "earlier_duplicate", "4", nil)
	add(a, "earlier_duplicate", "4", nil)
	add(a, nil, "1", nil)
	got := valueDelta(a, b, 100)
	if got.Excluded != 4 || got.BecameUsable != 1 || got.BecameUnusable != 1 || got.Added != 1 || got.Removed != 1 || got.TotalChanges != 4 || len(got.Changes) != 4 || got.Compared != 0 || !got.Partial {
		t.Fatalf("%+v", got)
	}
	for _, want := range []ValueChange{
		{KeySHA: snapshot.Hash([]byte(`["earlier"]`)), Kind: "removed"},
		{KeySHA: snapshot.Hash([]byte(`["later"]`)), Kind: "added", Current: "0"},
		{KeySHA: snapshot.Hash([]byte(`["redacted"]`)), Kind: "became_usable", Current: "0"},
		{KeySHA: snapshot.Hash([]byte(`["missing"]`)), Kind: "became_unusable", Previous: "1"},
	} {
		if !slices.Contains(got.Changes, want) {
			t.Fatal(got.Changes)
		}
	}
}

func TestValueDeltaDigestAndWindows(t *testing.T) {
	a, b := newValueIndex("value"), newValueIndex("value")
	for _, k := range []string{"private-key-z", "private-key-a", "private-key-b"} {
		addDeltaRow(t, a, k, "912345", nil, "kg", "")
		addDeltaRow(t, b, k, "912346", nil, "kg", "")
	}
	counts := valueDelta(a, b, 0)
	full := valueDelta(a, b, 3)
	one := valueDelta(a, b, 1)
	if counts.Changes != nil || full.TotalChanges != 3 || len(full.Changes) != 3 || len(one.Changes) != 1 || one.Changes[0] != full.Changes[0] || counts.ChangesSHA != full.ChangesSHA || full.ChangesSHA != one.ChangesSHA {
		t.Fatal(counts, full, one)
	}
	raw, err := json.Marshal(counts)
	if err != nil || bytes.Contains(raw, []byte(`"changes"`)) || bytes.Contains(raw, []byte(`"912345"`)) {
		t.Fatal(string(raw), err)
	}
	var lines strings.Builder
	for i, change := range full.Changes {
		if i > 0 && full.Changes[i-1].KeySHA >= change.KeySHA {
			t.Fatal("unsorted key hashes")
		}
		if err := json.NewEncoder(&lines).Encode(change); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Contains(lines.String(), "private-key") || snapshot.Hash([]byte(lines.String())) != full.ChangesSHA {
		t.Fatal(lines.String())
	}
	a.More = true
	if got := valueDelta(a, b, 0); !got.Partial || got.ChangesSHA != full.ChangesSHA {
		t.Fatal(got)
	}
	a.More = false
	b.Offset = 2
	if !valueDelta(a, b, 0).Partial {
		t.Fatal("offset lost")
	}
	if got := valueDelta(a, a, 100); got.TotalChanges != 0 || got.Unchanged != 3 || got.ChangesSHA != snapshot.Hash(nil) {
		t.Fatal(got)
	}
	for i := range 110 {
		addDeltaRow(t, b, fmt.Sprint(i), "0", nil, "kg", "")
	}
	if got := valueDelta(a, b, 300); len(got.Changes) != 100 || got.TotalChanges != 113 || got.Added != 110 {
		t.Fatal(got)
	}
}
