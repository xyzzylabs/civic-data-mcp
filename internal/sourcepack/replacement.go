package sourcepack

import (
	"crypto/sha1" // Commons publishes SHA-1 for file identity checks.
	"encoding/hex"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/archiveimage"
	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const maxRationale = 320

// Replacement is an explicit choice of a different image. It cannot provide
// a license or override the publisher evidence on either record.
type Replacement struct {
	Key       string `json:"key" jsonschema:"Label of a rejected single-record archive image metadata pin in images or items."`
	ImageID   string `json:"image_capture_id" jsonschema:"Verified JPEG capture of a different approved work."`
	Rationale string `json:"rationale" jsonschema:"Operator explanation of the choice and differences. One line for the manifest and credits. Do not include private details."`
}

// Decision keeps the reason for the exclusion separate from the operator's
// explanation. The outer Item refers to the bytes actually included.
type Decision struct {
	OriginalID         string `json:"original_capture_id"`
	OriginalArchive    string `json:"original_archive"`
	OriginalIdentifier string `json:"original_identifier"`
	OriginalRecordURL  string `json:"original_record_url"`
	OriginalStatus     string `json:"original_status"`
	OriginalReason     string `json:"original_reason"`
	ImageID            string `json:"image_capture_id"`
	Rationale          string `json:"rationale"`
}

var (
	invalidReplacement = fail("invalid_request", "expected one explicit replacement per rejected archive metadata pin, a different image capture and a short single-line rationale")
	sameWork           = fail("rights_conflict", "a replacement cannot be the excluded archive record, an alias, named derivative or the same file")
)

func validRationale(s string) bool {
	if strings.TrimSpace(s) == "" || !utf8.ValidString(s) || utf8.RuneCountInString(s) > maxRationale {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return false
		}
	}
	return true
}

func (q Request) validateReplacements(pins []Pin) error {
	if len(q.Replacements) > len(pins) {
		return invalidReplacement
	}
	originals := map[string]string{}
	for _, p := range pins {
		if p.Kind == "archive_image" {
			originals[p.Key] = p.ID
		}
	}
	for _, r := range q.Replacements {
		id, ok := originals[r.Key]
		if !ok || id == r.ImageID || !snapshot.DigestPattern.MatchString(r.ImageID) || !validRationale(r.Rationale) {
			return invalidReplacement
		}
		delete(originals, r.Key)
	}
	return nil
}

func sameRecord(a, b *archiveimage.Page) bool {
	return SameWork(a.Archive, a.Rows[0], b.Archive, b.Rows[0])
}

// SameWork vetoes aliases, duplicate files and named derivatives of the
// excluded work. This is a conservative filter, not visual identification.
func SameWork(first string, x archiveimage.Record, second string, y archiveimage.Record) bool {
	if x.Original != "" && x.Original == y.Original || x.RecordURL != "" && x.RecordURL == y.RecordURL || x.PublisherSHA1 != "" && strings.EqualFold(x.PublisherSHA1, y.PublisherSHA1) {
		return true
	}
	if first == "commons" {
		name := catalog.Normalize(strings.TrimPrefix(x.Identifier, "File:"))
		for _, raw := range []string{y.Description, y.Attribution, y.Title} {
			if raw == "" || name == "" {
				continue
			}
			if decoded, err := url.PathUnescape(raw); err == nil {
				raw = decoded
			}
			if strings.Contains(" "+catalog.Normalize(raw)+" ", " "+name+" ") {
				return true
			}
		}
	}
	if first != second {
		return false
	}
	if first == "commons" {
		normalize := func(s string) string { return strings.Join(strings.Fields(strings.ReplaceAll(s, "_", " ")), " ") }
		return strings.EqualFold(normalize(x.Identifier), normalize(y.Identifier))
	}
	return x.Identifier == y.Identifier
}

func withReplacement(original, selected evidence, choice Replacement) (evidence, error) {
	// A catalog summary cannot establish that rights were checked. A page
	// containing several records also cannot identify the intended original.
	if original.Status != "rights_review_required" || original.Image == nil || original.Image.Image != nil || len(original.Image.Rows) != 1 ||
		(original.Image.Archive == "icgc" || original.Image.Archive == "mdc") && original.Image.PublisherTotal != nil {
		return evidence{}, invalidReplacement
	}
	if selected.Status != "included" {
		return evidence{}, fail(selected.Status, "replacement requires a verified eligible image file")
	}
	if selected.Image == nil || selected.Image.Image == nil || len(selected.Image.Rows) != 1 || !selected.Image.Rows[0].Eligible {
		return evidence{}, invalidReplacement
	}
	if sameRecord(original.Image, selected.Image) {
		return evidence{}, sameWork
	}
	selected.Excluded = original.Image
	selected.Replacement = &Decision{
		OriginalID:         original.ID,
		OriginalArchive:    original.Image.Archive,
		OriginalIdentifier: original.Image.Rows[0].Identifier,
		OriginalRecordURL:  original.RecordURL,
		OriginalStatus:     original.Status,
		OriginalReason:     original.Reason,
		ImageID:            selected.ID,
		Rationale:          choice.Rationale,
	}
	return selected, nil
}

// A Commons checksum can also reveal an exact duplicate coming through a
// different archive without publisher checksums. It can only veto an asset.
func (m manifest) excludedChecksums() map[string]bool {
	blocked := map[string]bool{}
	for _, e := range m.Items {
		if e.Excluded != nil {
			if s := e.Excluded.Rows[0].PublisherSHA1; len(s) == 40 {
				blocked[strings.ToLower(s)] = true
			}
		}
	}
	return blocked
}

func blockedFile(blocked map[string]bool, b []byte) bool {
	if len(blocked) == 0 {
		return false
	}
	checksum := sha1.Sum(b)
	return blocked[hex.EncodeToString(checksum[:])]
}
