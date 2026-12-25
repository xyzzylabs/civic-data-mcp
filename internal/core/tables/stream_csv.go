package tables

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	maxCSVFileBytes        = 512 << 20
	maxCSVFileRows         = 5_000_000
	maxCSVTotalBytes int64 = 2 << 30
	maxCSVTotalRows        = 10_000_000
	maxCSVTotalCells       = 100_000_000
	maxCSVHeader           = 256 << 10
	maxCSVRecord           = 8 << 20
)

type csvScan struct {
	fields       []string
	parquetTypes []string
	decoded      int64
	visit        func(fields, row []string) error
	bytes        int64
	rows, cells  int
}

// Scan streams pinned CSV or flat Parquet tables and preserves the caller's file order and the first visible header's
// order. Reordered columns in later parts are aligned by exact name. The
// slices are borrowed only until visit returns. Discard provisional results
// on any error, including a failed digest check after the last callback.
func Scan(ctx context.Context, root, id string, parts []string, visit func(fields, row []string) error) (Scope, error) {
	if ctx.Err() != nil {
		return Scope{}, ctx.Err()
	}
	if (id != "" && len(parts) != 0) || (id == "" && (len(parts) < 2 || len(parts) > 16)) {
		return Scope{}, invalid("supply one table_id or 2 to 16 ordered table_ids")
	}
	var scope Scope
	var first TablePin
	seen := map[string]bool{}
	s := csvScan{visit: visit}
	ids := parts
	if id != "" {
		ids = []string{id}
	}
	for i, id := range ids {
		if slices.Contains(ids[:i], id) {
			return Scope{}, invalid("repeated table partition")
		}
		p, err := ReadPin(root, id)
		if err != nil {
			return Scope{}, err
		}
		if !p.Streamable() {
			return Scope{}, invalid("streaming requires CSV or flat Parquet tables")
		}
		if i == 0 {
			first = p
		} else if p.Format != first.Format || seen[p.SHA256] || p.DatasetID != first.DatasetID || p.AccessDate != first.AccessDate || !slices.Equal(p.Columns, first.Columns) {
			return Scope{}, fail("incompatible_tables", "use distinct partitions with matching format, dataset, date and projection")
		}
		seen[p.SHA256] = true
		info, err := s.part(ctx, filepath.Join(root, TableDir, id, "source"), p, id, "")
		if err != nil {
			return Scope{}, err
		}
		if i == 0 {
			scope = fileScope(info)
		}
		if len(ids) > 1 {
			scope.Table = nil
			scope.Tables = append(scope.Tables, info)
		}
	}
	scope.Rows = s.rows
	return scope, nil
}

// Verify every raw byte before interpreting the encoding or emitting rows.
// Import uses a private staged copy. Reads do not require a writable store.
func (s *csvScan) part(ctx context.Context, path string, p TablePin, id, target string) (TableInfo, error) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return TableInfo{}, fail("missing_file", "expected a local regular file")
	}
	if st.Size() > maxCSVFileBytes || st.Size()+s.bytes > maxCSVTotalBytes {
		return TableInfo{}, fail("budget_exceeded", "table exceeds file or combined byte budget")
	}
	f, err := os.Open(path)
	if err != nil {
		return TableInfo{}, fail("store_error", "cannot open table file")
	}
	defer f.Close()
	if now, err := f.Stat(); err != nil || !os.SameFile(now, st) {
		return TableInfo{}, fail("store_error", "table changed while opening")
	}
	if p.Format == "parquet" {
		return s.parquetPart(ctx, f, st.Size(), p, id, target)
	}
	h := sha256.New()
	var dst io.Writer = h
	var out *os.File
	if target != "" {
		out, err = os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0400)
		if err != nil {
			return TableInfo{}, fail("store_error", "cannot stage CSV")
		}
		dst = io.MultiWriter(h, out)
	}
	r := io.TeeReader(io.LimitReader(f, st.Size()+1), dst)
	header, isUTF8, nul, err := inspectCSV(ctx, r, st.Size())
	if out != nil && out.Close() != nil {
		return TableInfo{}, fail("store_error", "cannot finish CSV staging")
	}
	if err != nil {
		return TableInfo{}, err
	}
	if hex.EncodeToString(h.Sum(nil)) != p.SHA256 {
		return TableInfo{}, fail("digest_mismatch", "local table differs from its pinned digest")
	}
	if nul {
		return TableInfo{}, fail("schema_changed", "expected CSV text")
	}
	delim, err := csvSeparator(header, st.Size(), isUTF8)
	if err != nil {
		return TableInfo{}, err
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return TableInfo{}, fail("store_error", "cannot rewind CSV")
	}
	// Repeat the digest on the exact bytes used for parsing. A source
	// mutation between inspection and execution invalidates the whole scan.
	h.Reset()
	r = io.TeeReader(io.LimitReader(f, st.Size()+1), h)
	if bytes.HasPrefix(header, []byte("\ufeff")) {
		if _, err = io.CopyN(io.Discard, r, 3); err != nil {
			return TableInfo{}, fail("store_error", "cannot read CSV prefix")
		}
	}
	reader := csv.NewReader(&csvGuard{r: r, sep: byte(delim)})
	reader.Comma = delim
	reader.ReuseRecord = true
	record, err := reader.Read()
	if err != nil {
		return TableInfo{}, fail("schema_changed", "invalid CSV header")
	}
	info := TableInfo{Pin: p, ID: id, Bytes: int(st.Size())}
	if !isUTF8 {
		info.Note = "Decoded non-UTF-8 CSV using Windows-1252."
		if err = decodeWestern(record); err != nil {
			return TableInfo{}, err
		}
	}
	cols, err := s.projection(record, p.Columns)
	if err != nil {
		return TableInfo{}, err
	}
	row := make([]string, len(cols))
	for {
		if ctx.Err() != nil {
			return TableInfo{}, ctx.Err()
		}
		rec, err := reader.Read()
		if err == io.EOF {
			break
		}
		if _, ok := err.(*csv.ParseError); ok {
			return TableInfo{}, fail("schema_changed", "malformed CSV or inconsistent column count")
		}
		if err != nil {
			return TableInfo{}, err
		}
		info.Rows++
		s.rows++
		s.cells += len(rec)
		if info.Rows > maxCSVFileRows || s.rows > maxCSVTotalRows || s.cells > maxCSVTotalCells {
			return TableInfo{}, fail("budget_exceeded", "CSV exceeds the row or source cell budget")
		}
		if !isUTF8 {
			if err = decodeWestern(rec); err != nil {
				return TableInfo{}, err
			}
		}
		if s.visit != nil {
			for i, j := range cols {
				row[i] = rec[j]
			}
			if err = s.visit(s.fields, row); err != nil {
				return TableInfo{}, err
			}
		}
	}
	if ctx.Err() != nil {
		return TableInfo{}, ctx.Err()
	}
	if hex.EncodeToString(h.Sum(nil)) != p.SHA256 {
		return TableInfo{}, fail("digest_mismatch", "CSV changed during scan")
	}
	if info.Rows == 0 {
		return TableInfo{}, invalid("table has no records")
	}
	s.bytes += st.Size()
	return info, nil
}

func (s *csvScan) projection(header, selected []string) ([]int, error) {
	available := map[string]int{}
	var names []string
	for i, name := range header {
		name = strings.TrimSpace(name)
		if _, exists := available[name]; name == "" || exists {
			return nil, fail("schema_changed", "blank or repeated field name")
		}
		available[name] = i
		if len(selected) == 0 || slices.Contains(selected, name) {
			names = append(names, name)
		}
	}
	if len(selected) > 0 && len(names) != len(selected) {
		return nil, invalid("unknown projection column")
	}
	if s.fields == nil {
		s.fields = names
	}
	cols := make([]int, len(s.fields))
	for i, k := range s.fields {
		pos, ok := available[k]
		if !ok || len(names) != len(s.fields) {
			return nil, fail("incompatible_tables", "partition schemas differ")
		}
		cols[i] = pos
	}
	return cols, nil
}

// Retain a bounded prefix for the delimiter probe. Do not decide the
// encoding on this prefix alone. A later byte can change the whole file.
func inspectCSV(ctx context.Context, r io.Reader, size int64) ([]byte, bool, bool, error) {
	buf := make([]byte, 128<<10)
	var prefix []byte
	var read int64
	valid := true
	nul := false
	carry := 0
	for {
		if ctx.Err() != nil {
			return nil, false, false, ctx.Err()
		}
		n, err := r.Read(buf[carry:])
		if err != nil && err != io.EOF {
			return nil, false, false, fail("store_error", "cannot read or stage CSV")
		}
		read += int64(n)
		b := buf[carry : carry+n]
		prefix = append(prefix, b[:min(len(b), maxCSVHeader+1-len(prefix))]...)
		nul = nul || bytes.IndexByte(b, 0) >= 0
		b = buf[:carry+n]
		carry = 0
		if valid {
			// Leave the last potential split code point for the next chunk.
			if err != io.EOF && len(b) > 0 && b[len(b)-1] >= utf8.RuneSelf {
				j := len(b) - 1
				for j > 0 && len(b)-j < utf8.UTFMax && !utf8.RuneStart(b[j]) {
					j--
				}
				if !utf8.FullRune(b[j:]) {
					carry = len(b) - j
				}
			}
			valid = utf8.Valid(b[:len(b)-carry])
			copy(buf, b[len(b)-carry:])
		}
		if err == io.EOF {
			break
		}
	}
	if read != size {
		return nil, false, false, fail("digest_mismatch", "CSV length changed")
	}
	return prefix, valid, nul, nil
}

func csvSeparator(prefix []byte, size int64, isUTF8 bool) (rune, error) {
	data := bytes.TrimPrefix(prefix, []byte("\ufeff"))
	start := bytes.TrimSpace(data)
	if !isUTF8 {
		// In Windows-1252 a single 0xa0 is a nonbreaking space.
		start = data
		for len(start) > 0 && (start[0] == 0xa0 || start[0] == ' ' || start[0] >= '\t' && start[0] <= '\r') {
			start = start[1:]
		}
	}
	if bytes.HasPrefix(start, []byte("<")) {
		return 0, fail("schema_changed", "expected CSV text")
	}
	var delim rune
	var width int
	for _, sep := range []rune{',', ';', '\t', '|'} {
		r := csv.NewReader(bytes.NewReader(data))
		r.Comma = sep
		header, err := r.Read()
		if err == nil && len(header) > width && r.InputOffset() <= maxCSVHeader &&
			(r.InputOffset() < int64(len(data)) || size <= int64(len(prefix))) {
			width = len(header)
			delim = sep
		}
	}
	if width < 2 || width > 512 {
		return 0, fail("schema_changed", "expected 2 to 512 CSV fields in a header up to 256 KiB")
	}
	return delim, nil
}

// encoding/csv can allocate for an entire malformed record before
// reporting a width error. Bound both raw size and unquoted separators.
// Escaped double quotes toggle twice. The CSV decoder validates syntax.
type csvGuard struct {
	r            io.Reader
	sep          byte
	quoted       bool
	size, commas int
}

func (g *csvGuard) Read(buf []byte) (int, error) {
	n, err := g.r.Read(buf)
	if err != nil && err != io.EOF {
		return 0, fail("store_error", "cannot read CSV")
	}
	size, commas, quoted := g.size, g.commas, g.quoted
	sep := g.sep
	for _, b := range buf[:n] {
		size++
		if size > maxCSVRecord {
			return 0, fail("budget_exceeded", "CSV record exceeds 8 MiB")
		}
		if b == '"' {
			quoted = !quoted
		}
		if !quoted {
			switch b {
			case '\n':
				size, commas = 0, 0
			case sep:
				commas++
				if commas >= 512 {
					return 0, fail("schema_changed", "more than 512 CSV fields")
				}
			}
		}
	}
	g.size, g.commas, g.quoted = size, commas, quoted
	return n, err
}

// Match the local portal CSV decoder, including its undefined byte errors.
// CSV punctuation and line endings are ASCII in both supported encodings.
func decodeWestern(record []string) error {
	extra := []rune("€�‚ƒ„…†‡ˆ‰Š‹Œ�Ž��‘’“”•–—˜™š›œ�žŸ")
	for i, v := range record {
		start := 0
		for start < len(v) && v[start] < 128 {
			start++
		}
		if start == len(v) {
			continue
		}
		var out strings.Builder
		out.Grow(len(v))
		out.WriteString(v[:start])
		for j := start; j < len(v); j++ {
			b := v[j]
			r := rune(b)
			if b >= 128 && b < 160 {
				r = extra[b-128]
				if r == '�' {
					return fail("schema_changed", "unsupported file encoding")
				}
			}
			out.WriteRune(r)
		}
		record[i] = out.String()
	}
	return nil
}

// Bind once on the first nonempty record. The scan always presents later
// partitions in the same column order, including for reordered headers.
func Positions(fields, names []string) ([]int, error) {
	pos := make([]int, len(names))
	for i, k := range names {
		pos[i] = slices.Index(fields, k)
		if pos[i] < 0 || strings.TrimSpace(k) == "" || slices.Contains(names[:i], k) {
			return nil, invalid("unknown or repeated table column")
		}
	}
	return pos, nil
}
