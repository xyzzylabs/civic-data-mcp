package portaljoin

import (
	"bufio"
	"context"
	"encoding/binary"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/parquet-go/parquet-go/encoding/thrift"
	"github.com/parquet-go/parquet-go/format"
)

// Validate allocations described in the file before handing a pinned file
// to the Parquet reader. Neither compression ratios nor the footer alone
// are sufficient to bound the number or size of pages decoded.
const (
	maxParquetFooter = 8 << 20
	maxParquetPage   = 16 << 20
	maxParquetGroup  = 256 << 20
	maxParquetPages  = 250000
)

// Keep compact-protocol collection and binary lengths bounded as well.
// Large declared lengths can occur in an otherwise tiny malformed footer.
type compactReader = thrift.Reader
type parquetMetadata struct {
	compactReader
	remaining int
}

func decodeParquetMetadata(r io.Reader, budget int, dst any) error {
	p := thrift.CompactProtocol{}
	bounded := &parquetMetadata{p.NewReader(r), budget}
	return thrift.NewDecoder(bounded).Decode(dst)
}

func (r *parquetMetadata) ReadList() (thrift.List, error) {
	l, err := r.compactReader.ReadList()
	if l.Size < 0 || l.Size > 16384 || int(l.Size) > r.remaining {
		return l, fail("budget_exceeded", "invalid Parquet metadata list size")
	}
	r.remaining -= int(l.Size)
	return l, err
}

func (r *parquetMetadata) ReadBytes() ([]byte, error) {
	n, err := r.compactReader.ReadLength()
	if err != nil {
		return nil, err
	}
	if n < 0 || n > r.remaining {
		return nil, fail("budget_exceeded", "invalid Parquet metadata byte size")
	}
	r.remaining -= n
	b := make([]byte, n)
	_, err = io.ReadFull(r.Reader(), b)
	return b, err
}
func (r *parquetMetadata) ReadString() (string, error) {
	b, err := r.ReadBytes()
	return string(b), err
}

func (s *csvScan) checkParquet(ctx context.Context, f *os.File, size int64) error {
	var tail [8]byte
	if _, err := f.ReadAt(tail[:], size-8); err != nil || string(tail[4:]) != "PAR1" {
		return fail("schema_changed", "expected a Parquet footer")
	}
	length := int64(binary.LittleEndian.Uint32(tail[:4]))
	if length == 0 || length > maxParquetFooter || length > size-12 {
		return fail("budget_exceeded", "invalid or oversized Parquet footer")
	}
	limit := size - 8 - length
	section := io.NewSectionReader(f, limit, length)
	var meta format.FileMetaData
	if err := decodeParquetMetadata(bufio.NewReader(section), int(length), &meta); err != nil {
		return fail("schema_changed", "malformed Parquet metadata")
	}
	cols := len(meta.Schema) - 1
	if cols < 1 || cols > 512 || meta.Schema[0].NumChildren.V != int32(cols) || meta.Schema[0].Type.Valid {
		return fail("unsupported_format", "expected 1 to 512 flat Parquet fields")
	}
	if meta.EncryptionAlgorithm.AesGcmV1 != nil || meta.EncryptionAlgorithm.AesGcmCtrV1 != nil {
		return fail("unsupported_format", "encrypted Parquet is unsupported")
	}
	for _, field := range meta.Schema[1:] {
		if len(field.Name) > 256 || !utf8.ValidString(field.Name) || strings.IndexByte(field.Name, 0) >= 0 || strings.TrimSpace(field.Name) != field.Name || field.Name == "" {
			return fail("schema_changed", "invalid Parquet field name")
		}
		if !field.Type.Valid || field.NumChildren.V != 0 || !field.RepetitionType.Valid || (field.RepetitionType.V != format.Required && field.RepetitionType.V != format.Optional) {
			return fail("unsupported_format", "nested and repeated Parquet columns are unsupported")
		}
		if field.Type.V == format.FixedLenByteArray && (!field.TypeLength.Valid || field.TypeLength.V < 1 || field.TypeLength.V > 16) {
			return fail("unsupported_format", "invalid fixed-width Parquet column")
		}
	}
	if meta.NumRows < 1 || meta.NumRows > maxCSVFileRows || int64(s.rows)+meta.NumRows > maxCSVTotalRows || int64(s.cells)+meta.NumRows*int64(cols) > maxCSVTotalCells {
		return fail("budget_exceeded", "Parquet exceeds row or source cell limits or contains no rows")
	}
	var rows, raw int64
	pages := 0
	for _, g := range meta.RowGroups {
		if len(g.Columns) != cols || g.NumRows < 1 || g.NumRows > meta.NumRows-rows {
			return fail("schema_changed", "invalid Parquet row group")
		}
		rows += g.NumRows
		var groupBytes int64
		for i, chunk := range g.Columns {
			if chunk.FilePath != "" || len(chunk.EncryptedColumnMetadata) != 0 || chunk.CryptoMetadata.EncryptionWithColumnKey != nil || chunk.CryptoMetadata.EncryptionWithFooterKey != nil {
				return fail("unsupported_format", "external and encrypted column chunks are unsupported")
			}
			c := chunk.MetaData
			if len(c.PathInSchema) != 1 || c.PathInSchema[0] != meta.Schema[i+1].Name || c.Type != meta.Schema[i+1].Type.V || c.NumValues != g.NumRows {
				return fail("schema_changed", "inconsistent Parquet column metadata")
			}
			offset := c.DataPageOffset
			if c.DictionaryPageOffset != 0 {
				offset = c.DictionaryPageOffset
			}
			if offset < 4 || offset > limit || c.TotalCompressedSize <= 0 || c.TotalCompressedSize > limit-offset || c.TotalUncompressedSize <= 0 || c.TotalUncompressedSize > maxParquetGroup-groupBytes {
				return fail("budget_exceeded", "invalid chunk or Parquet row group exceeds 256 MiB uncompressed")
			}
			groupBytes += c.TotalUncompressedSize
			if err := checkParquetPages(ctx, f, offset, c, &pages); err != nil {
				return err
			}
		}
		raw += groupBytes
		if raw > maxCSVTotalBytes {
			return fail("budget_exceeded", "Parquet exceeds 2 GiB of declared uncompressed data")
		}
	}
	if rows != meta.NumRows {
		return fail("schema_changed", "Parquet footer row count mismatch")
	}
	return nil
}

func checkParquetPages(ctx context.Context, f *os.File, offset int64, c format.ColumnMetaData, pages *int) error {
	end := offset + c.TotalCompressedSize
	var values, expanded int64
	dictionary := false
	for offset < end {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		*pages++
		if *pages > maxParquetPages {
			return fail("budget_exceeded", "too many Parquet pages")
		}
		const maxHeader = 512 << 10
		section := io.NewSectionReader(f, offset, min(end-offset, maxHeader))
		r := bufio.NewReader(section)
		var h format.PageHeader
		if err := decodeParquetMetadata(r, maxHeader, &h); err != nil {
			return fail("schema_changed", "invalid Parquet page header")
		}
		read, _ := section.Seek(0, io.SeekCurrent)
		length := read - int64(r.Buffered())
		offset += length
		if length <= 0 || h.CompressedPageSize < 0 || h.CompressedPageSize > maxParquetPage || int64(h.CompressedPageSize) > end-offset || h.UncompressedPageSize < 0 || h.UncompressedPageSize > maxParquetPage {
			return fail("budget_exceeded", "invalid Parquet page length or page over 16 MiB")
		}
		offset += int64(h.CompressedPageSize)
		expanded += length + int64(h.UncompressedPageSize)
		switch {
		case h.Type == format.DataPage && h.DataPageHeader.Valid && h.DataPageHeader.V.NumValues > 0:
			values += int64(h.DataPageHeader.V.NumValues)
		case h.Type == format.DataPageV2 && h.DataPageHeaderV2.Valid:
			d := h.DataPageHeaderV2.V
			if d.NumRows <= 0 || d.NumRows != d.NumValues || d.NumNulls < 0 || d.NumNulls > d.NumValues || d.DefinitionLevelsByteLength < 0 || d.RepetitionLevelsByteLength != 0 || d.DefinitionLevelsByteLength > h.CompressedPageSize {
				return fail("schema_changed", "invalid flat Parquet page")
			}
			values += int64(d.NumValues)
		case h.Type == format.DictionaryPage && h.DictionaryPageHeader.Valid && !dictionary && values == 0 && h.DictionaryPageHeader.V.NumValues >= 0 && int64(h.DictionaryPageHeader.V.NumValues) <= c.NumValues:
			dictionary = true
		default:
			return fail("schema_changed", "invalid Parquet page type or count")
		}
	}
	if values != c.NumValues || expanded != c.TotalUncompressedSize {
		return fail("schema_changed", "Parquet page totals disagree with chunk")
	}
	return nil
}
