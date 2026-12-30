// Package payloadcheck validates bounded in-memory payloads without fetching,
// persisting, extracting or returning any content. A match does not establish
// origin, rights, safety, meaning or coverage of the publisher's dataset.
package payloadcheck

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
)

const (
	MaxBytes  = 16 << 20
	MaxPrefix = 8192
	MaxFields = 64
	MaxRows   = 100000
)

// Report describes only what was checked. Rows counts data records and Files
// counts regular ZIP members. Reason codes never contain caller-supplied values.
type Report struct {
	Valid   bool     `json:"valid"`
	Level   string   `json:"level"`
	Reasons []string `json:"reasons"`
	Rows    int      `json:"rows"`
	Files   int      `json:"files"`
}

func reject(reason string) Report {
	return Report{Level: "rejected", Reasons: []string{reason}}
}

func textStart(data []byte) []byte {
	return bytes.TrimLeft(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), " \t\n\v\f\r")
}

var stationHeader = regexp.MustCompile("^[A-Z0-9]{11}[0-9]{4}(0[1-9]|1[0-2])[A-Z0-9]{4}")

// PrefixMatches implements the inexpensive payload-kind signature rules.
// Callers must bound the bytes. A match is never a full validation.
func PrefixMatches(kind string, data []byte) bool {
	switch kind {
	case "pdf":
		return bytes.HasPrefix(data, []byte("%PDF-"))
	case "zip":
		return bytes.HasPrefix(data, []byte("PK\x03\x04"))
	case "station":
		return bytes.IndexByte(data, 0) < 0 && stationHeader.Match(data)
	case "csv":
		line := textStart(data)
		if len(line) == 0 || bytes.IndexByte(data, 0) >= 0 || strings.IndexByte("<{[", line[0]) >= 0 {
			return false
		}
		if end := bytes.IndexAny(line, "\r\n"); end >= 0 {
			line = line[:end]
		}
		return bytes.ContainsAny(line, ",\t;")
	}
	return false
}

var errorPage = regexp.MustCompile("(?i)^(error[,;: ]+please\\b|access denied\\b|service unavailable\\b|too many requests\\b|(?:http/\\S+ +)?[45][0-9]{2} +[a-z])")

// Check accepts csv, station, pdf and zip. For CSV only, required supplies
// unique exact column names. A matching prefix always returns Valid=false.
// Complete means the caller supplied a whole file, not just a page of bytes.
func Check(data []byte, kind string, complete bool, required []string) Report {
	if kind != "csv" && kind != "zip" && kind != "pdf" && kind != "station" {
		return reject("unsupported_kind")
	}
	if len(required) > 0 && (kind != "csv" || !validFields(required)) {
		return reject("invalid_required_fields")
	}
	if len(data) > MaxBytes || !complete && len(data) > MaxPrefix {
		return reject("size_limit")
	}
	start := textStart(data)
	switch {
	case len(start) == 0:
		if !complete {
			return incomplete("insufficient_prefix")
		}
		return reject("empty_payload")
	case start[0] == '<':
		return reject("markup_instead_of_data")
	case start[0] == '{' || start[0] == '[':
		return reject("json_instead_of_data")
	case errorPage.Match(start):
		return reject("error_response")
	case (kind == "csv" || kind == "station") && bytes.IndexByte(data, 0) >= 0:
		return reject("binary_text")
	case kind == "csv" && (PrefixMatches("pdf", start) || PrefixMatches("zip", start)):
		return reject("format_mismatch")
	}
	if !complete {
		if PrefixMatches(kind, data) {
			return incomplete("prefix_only")
		}
		if bytes.HasPrefix([]byte("%PDF-"), data) && kind == "pdf" ||
			bytes.HasPrefix([]byte("PK\x03\x04"), data) && kind == "zip" ||
			kind == "station" && len(data) < 21 && !bytes.ContainsAny(data, "\r\n") ||
			kind == "csv" && !bytes.ContainsAny(start, "\r\n") {
			return incomplete("insufficient_prefix")
		}
		return reject("format_mismatch")
	}
	switch kind {
	case "csv":
		return checkCSV(data, required)
	case "station":
		return checkStation(data)
	case "zip":
		return checkZIP(data)
	default:
		return checkPDF(data)
	}
}

func incomplete(reason string) Report {
	return Report{Level: "prefix", Reasons: []string{reason}}
}

var (
	pdfHeader = regexp.MustCompile("^%PDF-(1\\.[0-7]|2\\.0)[\\r\\n]")
	pdfEnd    = regexp.MustCompile("startxref\\s+([0-9]+)\\s+%%EOF\\s*$")
	pdfObject = regexp.MustCompile("^[0-9]+\\s+[0-9]+\\s+obj\\b")
	pdfStream = regexp.MustCompile("/Type\\s*/XRef\\b")
)

// Only check the outer document structure, including the final cross-reference
// pointer. No page content, scripts or embedded streams are interpreted.
func checkPDF(data []byte) Report {
	if !pdfHeader.Match(data) {
		return reject("invalid_pdf_header")
	}
	tail := pdfEnd.FindSubmatch(data[max(0, len(data)-4096):])
	if tail == nil {
		return reject("missing_pdf_trailer")
	}
	pos, err := strconv.Atoi(string(tail[1]))
	if err != nil || pos >= len(data) {
		return reject("invalid_pdf_xref")
	}
	ref := data[pos:]
	if bytes.HasPrefix(ref, []byte("xref")) {
		if !bytes.Contains(ref, []byte("trailer")) || !bytes.Contains(data[:pos], []byte("endobj")) {
			return reject("invalid_pdf_xref")
		}
	} else if !pdfObject.Match(ref) || !pdfStream.Match(ref) || !bytes.Contains(ref, []byte("endstream")) {
		return reject("invalid_pdf_xref")
	}
	return Report{Valid: true, Level: "structure", Reasons: []string{}}
}
