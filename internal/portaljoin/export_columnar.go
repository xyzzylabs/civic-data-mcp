package portaljoin

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"hash"
	"io"
	"os"
	"path/filepath"

	"github.com/parquet-go/parquet-go"
	"github.com/parquet-go/parquet-go/compress/snappy"
)

type ColumnarReceipt struct {
	Source       TableInfo `json:"source"`
	Rows         int       `json:"rows"`
	Bytes        int64     `json:"bytes"`
	SHA256       string    `json:"sha256"`
	ValuesSHA256 string    `json:"values_sha256"`
	Pin          TablePin  `json:"derived_pin"`
	Note         string    `json:"note"`
}

func hashText(h hash.Hash, values []string) {
	var size [8]byte
	for _, s := range values {
		binary.BigEndian.PutUint64(size[:], uint64(len(s)))
		h.Write(size[:])
		io.WriteString(h, s)
	}
}

// ExportParquet converts the visible fields of a single verified CSV to
// required UTF-8 strings. A second decode compares every field and cell
// before publication. Empty CSV fields and leading zeros stay intact.
func ExportParquet(ctx context.Context, root, id, destination string) (ColumnarReceipt, error) {
	pin, err := readTablePin(root, id)
	if err != nil {
		return ColumnarReceipt{}, err
	}
	if pin.Format != "csv" {
		return ColumnarReceipt{}, invalid("export_parquet requires one CSV table")
	}
	// The longer format name can push an otherwise valid CSV pin over
	// the import ceiling. Do not publish a file with an unusable receipt.
	pin.Format = "parquet"
	if encoded, err := json.Marshal(pin); err != nil || len(encoded) > pinLimit {
		return ColumnarReceipt{}, invalid("derived Parquet pin exceeds 16 KiB")
	}
	if _, err = os.Lstat(destination); destination == "" || !os.IsNotExist(err) {
		return ColumnarReceipt{}, fail("export_error", "provide a new Parquet path")
	}
	f, err := os.CreateTemp(filepath.Dir(destination), ".pending-parquet-")
	if err != nil {
		return ColumnarReceipt{}, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	raw, cells := sha256.New(), sha256.New()
	var writer *parquet.Writer
	var pos []int
	var batch []parquet.Row
	var batchBytes, groupBytes int
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		n, err := writer.WriteRows(batch)
		if err != nil {
			return err
		}
		if n != len(batch) {
			return io.ErrShortWrite
		}
		clear(batch)
		batch = batch[:0]
		batchBytes = 0
		if groupBytes >= 16<<20 {
			groupBytes = 0
			return writer.Flush()
		}
		return nil
	}
	var fields []string
	scope, err := scanCSV(ctx, root, Input{TableID: id}, func(names, row []string) error {
		if writer == nil {
			group := parquet.Group{}
			for _, name := range names {
				if len(name) > 256 {
					return invalid("Parquet field names must fit 256 bytes")
				}
				group[name] = parquet.String()
			}
			schema := parquet.NewSchema("civic", group)
			for _, path := range schema.Columns() {
				fields = append(fields, path[0])
			}
			indexes, err := csvPositions(names, fields)
			if err != nil {
				return err
			}
			pos = indexes
			hashText(cells, fields)
			// A valid CSV cell may be several MiB long. Duplicating full text
			// extrema into page headers and the footer can exceed reader limits.
			options := []parquet.WriterOption{schema, parquet.MaxRowsPerRowGroup(65536), parquet.Compression(&snappy.Codec{}), parquet.DataPageStatistics(false)}
			for _, name := range fields {
				options = append(options, parquet.SkipPageBounds(name))
			}
			writer = parquet.NewWriter(io.MultiWriter(f, raw), options...)
		}
		r := make(parquet.Row, len(pos))
		for i, j := range pos {
			s := row[j]
			hashText(cells, []string{s})
			r[i] = parquet.ByteArrayValue([]byte(s)).Level(0, 0, i)
			batchBytes += len(s) + 4
			groupBytes += len(s) + 4
		}
		batch = append(batch, r)
		if len(batch) == 256 || batchBytes >= 1<<20 {
			return flush()
		}
		return nil
	})
	if err != nil {
		return ColumnarReceipt{}, err
	}
	if err = flush(); err != nil {
		return ColumnarReceipt{}, err
	}
	if err = writer.Close(); err != nil {
		return ColumnarReceipt{}, err
	}
	if err = f.Close(); err != nil {
		return ColumnarReceipt{}, err
	}
	pin.SHA256 = hex.EncodeToString(raw.Sum(nil))
	check := sha256.New()
	first := true
	scan := csvScan{visit: func(names, row []string) error {
		if first {
			hashText(check, names)
			first = false
		}
		hashText(check, row)
		return nil
	}}
	info, err := scan.part(ctx, f.Name(), pin, "", "")
	if err != nil {
		return ColumnarReceipt{}, err
	}
	if info.Rows != scope.Rows || string(cells.Sum(nil)) != string(check.Sum(nil)) {
		return ColumnarReceipt{}, fail("verification_failed", "Parquet round trip changed rows or values")
	}
	if err = ctx.Err(); err != nil {
		return ColumnarReceipt{}, err
	}
	if err = os.Link(f.Name(), destination); err != nil {
		return ColumnarReceipt{}, fail("export_error", "cannot publish a new output file")
	}
	return ColumnarReceipt{Source: *scope.Table, Rows: scope.Rows, Bytes: int64(info.Bytes), SHA256: pin.SHA256, ValuesSHA256: hex.EncodeToString(cells.Sum(nil)), Pin: pin, Note: "Local conversion to UTF-8 text. URL and access date refer to the original CSV. Keep this receipt with the derived pin."}, nil
}
