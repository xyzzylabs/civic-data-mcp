package strictinput

import (
	"encoding/csv"
	"strings"
	"unicode/utf8"
)

// CSV reads delimited records of the same width, preserving byte offsets.
type CSV struct {
	r    *csv.Reader
	text string
}

// NewCSV rejects a dangling CR that encoding/csv would otherwise discard.
func NewCSV(text string) (*CSV, bool) {
	return NewDelimited(text, ',')
}

// NewDelimited supports comma, semicolon or tab once the dialect is known.
func NewDelimited(text string, sep rune) (*CSV, bool) {
	if !strings.ContainsRune(",;\t", sep) || !utf8.ValidString(text) || strings.HasSuffix(text, "\r") {
		return nil, false
	}
	r := csv.NewReader(strings.NewReader(text))
	r.Comma = sep
	return &CSV{r, text}, true
}

func (c *CSV) More() bool    { return c.r.InputOffset() < int64(len(c.text)) }
func (c *CSV) Offset() int64 { return c.r.InputOffset() }

// Read rejects blank records before encoding/csv can skip them. Blank lines
// inside quoted fields remain valid because only record boundaries are checked.
func (c *CSV) Read() ([]string, bool) {
	rest := c.text[c.Offset():]
	if strings.HasPrefix(rest, "\n") || strings.HasPrefix(rest, "\r\n") {
		return nil, false
	}
	fields, err := c.r.Read()
	return fields, err == nil
}
