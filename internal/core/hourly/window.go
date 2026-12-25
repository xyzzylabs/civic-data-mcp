// Package hourly validates whole-hour windows within pinned monthly releases.
// Offsets are measured in elapsed hours so repeated civil hours stay distinct.
package hourly

import (
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type Request struct {
	SnapshotID string `json:"snapshot_id" jsonschema:"SHA-256 ID from local import"`
	Start      string `json:"start" jsonschema:"Inclusive whole hour in RFC3339 with the named zone's offset"`
	End        string `json:"end" jsonschema:"Exclusive whole hour in RFC3339 with the named zone's offset"`
	Timezone   string `json:"timezone" jsonschema:"Source IANA time zone"`
	Grain      string `json:"grain" jsonschema:"hour"`
}

type Lookup struct {
	EvidenceID string `json:"evidence_id" jsonschema:"Opaque ID from a local verified result"`
}

func fail(code, message string) error { return &snapshot.Error{Code: code, Message: message} }

// Boundary accepts an exact hour with its source zone's actual offset.
func Boundary(s string, loc *time.Location) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil || t.Minute() != 0 || t.Second() != 0 || t.Nanosecond() != 0 || s != t.In(loc).Format(time.RFC3339) {
		return time.Time{}, fail("invalid_request", "expected whole-hour RFC3339 timestamp with the source zone's offset")
	}
	return t.In(loc), nil
}

// CoverageRange returns month start and the half-open interval of elapsed
// hours selected by q. End may equal the beginning of the next month.
func CoverageRange(q Request, m snapshot.Manifest) (time.Time, int, int, error) {
	if q.Grain != "hour" {
		return time.Time{}, 0, 0, fail("invalid_request", "only hour grain is supported")
	}
	if q.Timezone != m.Timezone {
		return time.Time{}, 0, 0, fail("invalid_request", "expected source timezone")
	}
	start, end, err := snapshot.Month(m.DeclaredMonth, m.Timezone)
	if err != nil {
		return time.Time{}, 0, 0, err
	}
	a, err := Boundary(q.Start, start.Location())
	if err != nil {
		return time.Time{}, 0, 0, err
	}
	b, err := Boundary(q.End, start.Location())
	if err != nil {
		return time.Time{}, 0, 0, err
	}
	if !a.Before(b) {
		return time.Time{}, 0, 0, fail("invalid_request", "end must follow start")
	}
	if a.Before(start) || b.After(end) {
		return time.Time{}, 0, 0, fail("outside_coverage", "window outside the pinned month")
	}
	return start, int(a.Sub(start) / time.Hour), int(b.Sub(start) / time.Hour), nil
}

// Encode the two hour offsets in the locator. This makes evidence resolvable
// across processes without writes, a database or a mutable receipt cache.
const LocatorSuffix = `\.([0-9a-f]{64})\.([0-9]{1,3})\.([0-9]{1,3})\.([0-9a-f]{64})$`
