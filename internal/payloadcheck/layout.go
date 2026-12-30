package payloadcheck

import "bytes"

// CSVLayout returns the separator and raw header byte offset for a bounded
// CSV already validated by Check. The reason is empty on success.
func CSVLayout(data []byte) (sep rune, start int, reason string) {
	body := bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	sep, reason = delimiter(body)
	return sep, len(data) - len(body), reason
}
