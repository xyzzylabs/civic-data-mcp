// Package annualtable validates and projects bounded UTF-8 annual CSVs.
// Record evidence always refers to the original bytes, before CSV decoding.
package annualtable

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/strictinput"
)

const (
	MaxBytes   = 256 << 10
	MaxRecords = 5000
	MaxMetrics = 16
)

type pair struct {
	year  int
	group string
}

// Locator identifies a logical record and the selected column in a source.
// Start and End are half-open UTF-8 byte offsets, excluding only the outer
// line break. SHA256 binds that interval including its original CSV quoting.
type Locator struct {
	Record int    `json:"record"`
	Start  int64  `json:"start"`
	End    int64  `json:"end"`
	SHA256 string `json:"sha256"`
	Column string `json:"column"`
}

type record struct {
	pair
	ordinal int
	start   int64
	raw     string
	extra   []string
}

func digest(data string) string {
	h := sha256.Sum256([]byte(data))
	return hex.EncodeToString(h[:])
}

func (r record) locate(column string) Locator {
	return Locator{Record: r.ordinal, Start: r.start, End: r.start + int64(len(r.raw)), SHA256: digest(r.raw), Column: column}
}

func validName(s string) bool {
	return s != "" && len(s) <= 128 && utf8.ValidString(s) && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

func parseCount(s string) (*int, error) {
	if s == "" {
		return nil, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > 1_000_000_000 || strconv.Itoa(n) != s {
		return nil, errors.New("invalid annual count")
	}
	return &n, nil
}

func columns(header, names []string) ([]int, error) {
	if len(header) > 64 {
		return nil, errors.New("too many CSV columns")
	}
	index := make(map[string]int, len(header))
	for i, name := range header {
		if _, ok := index[name]; name == "" || ok {
			return nil, errors.New("invalid CSV header")
		}
		index[name] = i
	}
	positions := make([]int, len(names))
	for i, name := range names {
		n, ok := index[name]
		if !ok {
			return nil, errors.New("missing or repeated column selector")
		}
		delete(index, name)
		positions[i] = n
	}
	return positions, nil
}

type dialect struct {
	separator rune
	// The parser skips the BOM only for explicitly checked publisher files.
	headerStart int64
}

// Select year, group and any additional columns in caller order. The record
// ordinal counts logical data records, even with embedded newlines.
func scan(text string, format dialect, names []string, visit func(record) error) error {
	if len(text) > MaxBytes {
		return errors.New("annual CSV exceeds byte limit")
	}
	r, ok := strictinput.NewDelimited(text[format.headerStart:], format.separator)
	if !ok {
		return errors.New("invalid CSV encoding or terminator")
	}
	header, ok := r.Read()
	if !ok || !r.More() {
		return errors.New("expected CSV header and data")
	}
	positions, err := columns(header, names)
	if err != nil {
		return err
	}
	for ordinal := 1; r.More(); ordinal++ {
		if ordinal > MaxRecords {
			return errors.New("too many annual records")
		}
		start := format.headerStart + r.Offset()
		fields, ok := r.Read()
		if !ok {
			return errors.New("invalid CSV record")
		}
		yearText, group := fields[positions[0]], fields[positions[1]]
		year, err := strconv.Atoi(yearText)
		if err != nil || len(yearText) != 4 || year < 1900 || year > 2100 || !validName(group) {
			return errors.New("invalid year or group")
		}
		// Slice the original text because encoding/csv normalizes CRLF in fields.
		raw := text[start : format.headerStart+r.Offset()]
		if body, terminated := strings.CutSuffix(raw, "\n"); terminated {
			raw = strings.TrimSuffix(body, "\r")
		}
		rec := record{pair: pair{year, group}, ordinal: ordinal, start: start, raw: raw}
		for _, pos := range positions[2:] {
			rec.extra = append(rec.extra, fields[pos])
		}
		if err := visit(rec); err != nil {
			return err
		}
	}
	return nil
}
