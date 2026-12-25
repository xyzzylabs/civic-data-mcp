package portaljoin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/parquet-go/parquet-go"
)

// NUL cannot occur in a validated text cell. The sentinel never reaches
// JSON, group keys, filters, or the equality key encoding.
const parquetNull = "\x00"

func streamCell(s string) any {
	if s == parquetNull {
		return nil
	}
	return s
}

// Materialized readers share the exact same decoder and projection as the
// streaming paths. Cap expanded data as well as compressed file sizes.
func readParquet(ctx context.Context, root string, in Input) (table, error) {
	var t table
	textBytes := 0
	scope, err := scanCSV(ctx, root, in, func(names, values []string) error {
		if len(t.fields) == 0 {
			for _, name := range names {
				t.fields = append(t.fields, Field{Name: name, Type: "text"})
			}
			slices.SortFunc(t.fields, func(a, b Field) int { return strings.Compare(a.Name, b.Name) })
		}
		if len(t.rows) >= 500000 || (len(t.rows)+1)*len(names) > 4000000 {
			return fail("budget_exceeded", "materialized Parquet exceeds 500000 rows or four million visible cells")
		}
		row := make(Row, len(names))
		for j, name := range names {
			textBytes += len(values[j])
			if textBytes > 192<<20 {
				return fail("budget_exceeded", "materialized Parquet exceeds 192 MiB of text")
			}
			row[name] = streamCell(values[j])
		}
		t.rows = append(t.rows, row)
		return nil
	})
	if err != nil {
		return table{}, err
	}
	n := 0
	if scope.Table != nil {
		n = scope.Table.Bytes
	}
	for _, info := range scope.Tables {
		n += info.Bytes
	}
	if n > 192<<20 {
		return table{}, fail("budget_exceeded", "materialized Parquet input exceeds 192 MiB")
	}
	t.scope = scope
	return t, nil
}

func verifyParquet(ctx context.Context, f *os.File, size int64, p TablePin, target string) (result error) {
	h := sha256.New()
	var dst io.Writer = h
	if target != "" {
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0400)
		if err != nil {
			return fail("store_error", "cannot stage Parquet")
		}
		defer func() {
			if err := out.Close(); err != nil && result == nil {
				result = fail("store_error", "cannot finish Parquet staging")
			}
		}()
		dst = io.MultiWriter(h, out)
	}
	reader := io.NewSectionReader(f, 0, size+1)
	buf := make([]byte, 128<<10)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, err := reader.Read(buf)
		if err != nil && err != io.EOF {
			return fail("store_error", "cannot read Parquet")
		}
		if _, writeErr := dst.Write(buf[:n]); writeErr != nil {
			return fail("store_error", "cannot stage Parquet")
		}
		if err == io.EOF {
			break
		}
	}
	if hex.EncodeToString(h.Sum(nil)) != p.SHA256 {
		return fail("digest_mismatch", "local Parquet differs from its pinned digest")
	}
	return nil
}

func (s *csvScan) parquetPart(ctx context.Context, f *os.File, size int64, p TablePin, id, target string) (info TableInfo, err error) {
	if err = verifyParquet(ctx, f, size, p, target); err != nil {
		return TableInfo{}, err
	}
	// A corrupt third-party file must not crash a long-running stdio server.
	defer func() {
		if recover() != nil {
			info = TableInfo{}
			err = fail("schema_changed", "invalid Parquet encoding")
		}
	}()
	if err = s.checkParquet(ctx, f, size); err != nil {
		return TableInfo{}, err
	}
	file, err := parquet.OpenFile(f, size, parquet.SkipPageIndex(true), parquet.SkipBloomFilters(true))
	if err != nil {
		return TableInfo{}, fail("schema_changed", "cannot open Parquet file")
	}
	fields := file.Schema().Fields()
	names := make([]string, len(fields))
	for i, x := range fields {
		names[i] = x.Name()
	}
	positions, err := s.projection(names, p.Columns)
	if err != nil {
		return TableInfo{}, err
	}
	types := make([]parquetScalar, len(positions))
	labels := make([]string, len(types))
	for i, j := range positions {
		if types[i], err = parquetType(fields[j].Type()); err != nil {
			return TableInfo{}, err
		}
		labels[i] = fields[j].Type().String()
	}
	if s.parquetTypes == nil {
		s.parquetTypes = labels
	} else if !slices.Equal(s.parquetTypes, labels) {
		return TableInfo{}, fail("incompatible_tables", "visible Parquet column types changed")
	}
	row := make([]string, len(positions))
	for _, group := range file.RowGroups() {
		if err = s.decodeParquet(ctx, group, len(fields), positions, types, row); err != nil {
			return TableInfo{}, err
		}
	}
	if err = verifyParquet(ctx, f, size, p, ""); err != nil {
		return TableInfo{}, err
	}
	s.bytes += size
	return TableInfo{ID: id, Pin: p, Rows: int(file.NumRows()), Bytes: int(size), Note: "Flat Parquet normalized to scalar text. Nulls remain missing. UTC timestamps retain Z. Local timestamps have no offset."}, nil
}

func (s *csvScan) decodeParquet(ctx context.Context, group parquet.RowGroup, width int, positions []int, types []parquetScalar, row []string) error {
	// Decode only the pinned projection. The full source width still counts
	// toward the scan budget, and the digest and page preflight cover all bytes.
	chunks := group.ColumnChunks()
	selected := make([]parquet.ColumnChunk, len(positions))
	for i, j := range positions {
		selected[i] = chunks[j]
	}
	reader := parquet.NewColumnChunkRowReader(selected)
	defer reader.Close()
	batch := make([]parquet.Row, 128)
	var rows int64
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, err := reader.ReadRows(batch)
		if err != nil && err != io.EOF || n == 0 && err == nil {
			return fail("schema_changed", "cannot decode Parquet row group")
		}
		for _, values := range batch[:n] {
			if len(values) != len(positions) {
				return fail("schema_changed", "invalid Parquet row width")
			}
			bytes := 0
			for i, j := range positions {
				v := values[i]
				if v.Column() != j || v.RepetitionLevel() != 0 {
					return fail("schema_changed", "invalid Parquet column order")
				}
				text, why := types[i].text(v)
				if why != nil {
					return why
				}
				bytes += len(text)
				if bytes > maxCSVRecord {
					return fail("budget_exceeded", "Parquet record exceeds 8 MiB of scalar text")
				}
				row[i] = text
			}
			s.decoded += int64(bytes)
			if s.decoded > maxCSVTotalBytes {
				return fail("budget_exceeded", "Parquet exceeds 2 GiB of expanded text")
			}
			if s.visit != nil {
				if err := s.visit(s.fields, row); err != nil {
					return err
				}
			}
			rows++
		}
		if err == io.EOF {
			break
		}
	}
	if rows != group.NumRows() {
		return fail("schema_changed", "Parquet row count mismatch")
	}
	s.rows += int(rows)
	s.cells += int(rows) * width
	return nil
}
