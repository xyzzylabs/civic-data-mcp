package indicators

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// ValueDelta partitions the union of observed keys in two saved windows.
// Added and removed refer to key presence, even for an unusable cell.
// Only two usable observations can establish a numerical change.
type ValueDelta struct {
	Compared       int           `json:"compared"`
	Unchanged      int           `json:"unchanged"`
	Changed        int           `json:"changed"`
	Increased      int           `json:"increased"`
	Decreased      int           `json:"decreased"`
	Added          int           `json:"added" jsonschema:"Unique keys seen only in the later window."`
	Removed        int           `json:"removed" jsonschema:"Unique keys seen only in the earlier window."`
	BecameUsable   int           `json:"became_usable"`
	BecameUnusable int           `json:"became_unusable"`
	Excluded       int           `json:"excluded" jsonschema:"Keys duplicated on either side or unusable on both."`
	Partial        bool          `json:"partial" jsonschema:"A window has an offset, a further page or unkeyed rows. Even a complete query covers only its selection."`
	TotalChanges   int           `json:"total_changes" jsonschema:"All numerical, key presence and usability changes, before the detail limit."`
	ChangesSHA     string        `json:"changes_sha256"`
	Changes        []ValueChange `json:"changes,omitempty"`
}

// ValueChange carries exact rational strings in the canonical unit.
// Only changed cells have deltas. A missing number is distinct from "0".
type ValueChange struct {
	KeySHA   string `json:"key_sha256"`
	Kind     string `json:"kind"`
	Previous string `json:"previous,omitempty"`
	Current  string `json:"current,omitempty"`
	Delta    string `json:"delta,omitempty"`
}

func valueDelta(before, after *valueIndex, detailLimit int) ValueDelta {
	partial := func(v *valueIndex) bool { return v.Offset != 0 || v.More || v.NoKey != 0 }
	out := ValueDelta{Partial: partial(before) || partial(after)}
	var changes []ValueChange
	for key, prev := range before.cells {
		curr, present := after.cells[key]
		if before.duplicates[key] || after.duplicates[key] || (present && prev == "" && curr == "") {
			out.Excluded++
			continue
		}
		change := ValueChange{Previous: prev, Current: curr}
		switch {
		case !present:
			change.Kind = "removed"
			out.Removed++
		case prev == "":
			change.Kind = "became_usable"
			out.BecameUsable++
		case curr == "":
			change.Kind = "became_unusable"
			out.BecameUnusable++
		case prev == curr:
			out.Unchanged++
			continue
		default:
			// valueIndex stores canonical RatString values from mappedNumber.
			x, ok := new(big.Rat).SetString(prev)
			y, ok2 := new(big.Rat).SetString(curr)
			if !ok || !ok2 {
				out.Excluded++
				continue
			}
			diff := y.Sub(y, x)
			switch diff.Sign() {
			case 1:
				out.Increased++
			case -1:
				out.Decreased++
			default:
				out.Unchanged++
				continue
			}
			change.Kind = "changed"
			change.Delta = diff.RatString()
		}
		change.KeySHA = snapshot.Hash([]byte(key))
		changes = append(changes, change)
	}
	for key, curr := range after.cells {
		if _, present := before.cells[key]; present {
			continue
		}
		if after.duplicates[key] {
			out.Excluded++
			continue
		}
		out.Added++
		changes = append(changes, ValueChange{KeySHA: snapshot.Hash([]byte(key)), Kind: "added", Current: curr})
	}
	out.Changed = out.Increased + out.Decreased
	out.Compared = out.Changed + out.Unchanged
	out.TotalChanges = len(changes)
	// Hash all changes as JSON lines in key digest order. Neither page order
	// nor the number of examples returned can influence this digest.
	slices.SortFunc(changes, func(a, b ValueChange) int { return strings.Compare(a.KeySHA, b.KeySHA) })
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	for _, change := range changes {
		_ = enc.Encode(change) // Only strings are encoded into an infallible hash writer.
	}
	out.ChangesSHA = hex.EncodeToString(hash.Sum(nil))
	if detailLimit > 0 {
		out.Changes = slices.Clone(changes[:min(detailLimit, 100, len(changes))])
	}
	return out
}
