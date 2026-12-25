package tabular

import (
	"bytes"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Only exact, verified municipal objects receive a different read policy.
// A different revision, a pack table or a fixture uses the ordinary limits.
func tableByteLimit(m snapshot.Manifest) int {
	const mayBytes = 50792101
	if m.Profile == nil && !m.Input.Synthetic && m.Bytes == mayBytes &&
		m.Input.File == "2024_05_Maig_TRAMS_TRAMS.csv" &&
		m.Input.SHA256 == "7b58ee9acc2d0a34d79a09b53f79587abec722894d1bf6410957f4e3df0fd334" {
		return mayBytes
	}
	return maxBytes
}

// HasItineraryRepeat identifies the one verified edition whose physical
// prefix contains an extra header and two redundant, identical row blocks.
func HasItineraryRepeat(m snapshot.Manifest) bool {
	return m.Profile == nil && !m.Input.Synthetic && m.Bytes == 10288667 &&
		m.Input.File == "2024_06_Juny_ITINERARIS_ITINERARIS.csv" &&
		m.Input.SHA256 == "283777fda73474c99c622ad28b26c05b64ba41200f337d31b69c2e5a9ebc082a"
}

func removeItineraryRepeat(raw []byte) ([]byte, error) {
	const rows = 78
	const after = 2 + 3*rows
	lines := bytes.SplitAfterN(raw, []byte{'\n'}, after+1)
	if len(lines) != after+1 || !bytes.Equal(lines[0], lines[1]) {
		return nil, fail("schema_changed", "expected identical June itinerary headers")
	}
	for i := 2; i < 2+rows; i++ {
		if !bytes.Equal(lines[i], lines[i+rows]) || !bytes.Equal(lines[i], lines[i+2*rows]) {
			return nil, fail("schema_changed", "June itinerary repeat differs")
		}
	}
	// Join into a new buffer. Raw bytes, including all line endings, remain
	// untouched for snapshot verification and evidence export.
	return bytes.Join(append(lines[1:2+rows:2+rows], lines[after]), nil), nil
}
