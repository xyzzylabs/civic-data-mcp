// Package regionpins binds positional readers to the releases selected at
// process startup. It imports no adapters, pack files or acquisition code.
package regionpins

import (
	"encoding/json"
	"strings"
	"sync/atomic"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Release includes every field used to select a municipal mapping.
type Release struct {
	DatasetID, Publisher, Month string
	Input                       snapshot.Pin
	Profile                     *snapshot.Profile
}

type index map[string]bool

var current atomic.Pointer[index]

// Install runs once per provider process, before any request can arrive.
// Storing fingerprints keeps the index independent of mutable profile slices.
func Install(releases []Release) error {
	idx := make(index, len(releases))
	for _, r := range releases {
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		idx[snapshot.Hash(b)] = true
	}
	if !current.CompareAndSwap(nil, &idx) {
		return &snapshot.Error{Code: "invalid_pack", Message: "regional bindings already configured"}
	}
	return nil
}

// Kind never infers a known layout from a dataset name or column names alone.
func Kind(m snapshot.Manifest) string {
	idx := current.Load()
	if idx == nil || m.Profile == nil {
		return ""
	}
	b, err := json.Marshal(Release{m.DatasetID, m.Publisher, m.DeclaredMonth, m.Input, m.Profile})
	if err != nil || !(*idx)[snapshot.Hash(b)] {
		return ""
	}
	kind, _ := strings.CutPrefix(m.DatasetID, "pack:"+m.Profile.City+":")
	return kind
}
