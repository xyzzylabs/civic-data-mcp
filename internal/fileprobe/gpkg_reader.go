package fileprobe

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image/jpeg"
	"image/png"
	"io"
)

const gpReadBudget = 16 << 20

// GeoPackageReader checks one caller-supplied snapshot using offset reads.
// The source must stay unchanged, with the exact database length supplied.
// Read at most 16 MiB including the first page. Stop at the first supported
// record. A count of one describes the sample, never the number of records.
func GeoPackageReader(src io.ReaderAt, size int64) (level string, count int, reason string) {
	db, why := openGPProbe(src, size)
	if db == nil {
		if why == "geopackage_page_unavailable" {
			return "structure", 0, why
		}
		return "review", 0, why
	}
	return db.result(db.inspect())
}

func openGPProbe(src io.ReaderAt, size int64) (*gpProbe, string) {
	if src == nil || size < 1024 || size%512 != 0 {
		return nil, "invalid_geopackage_size"
	}
	// SQLite pages are at least 512 bytes. Read the rest of page one only
	// after validating both the page geometry and declared database size.
	first := make([]byte, 512)
	if !gpReadAt(src, first, 0) || string(first[:16]) != "SQLite format 3\x00" {
		return nil, "invalid_sqlite_header"
	}
	db := gpHeader(first, size)
	if db == nil {
		return nil, "invalid_geopackage_header"
	}
	if db.size > len(first) {
		db.prefix = make([]byte, db.size)
		copy(db.prefix, first)
		if !gpReadAt(src, db.prefix[len(first):], int64(len(first))) {
			return nil, "geopackage_page_unavailable"
		}
	}
	db.randomAccess = true
	db.maxExtra = gpReadBudget/db.size - 1
	db.fetch = func(off, n int64) ([]byte, error) {
		if off < int64(db.size) || n != int64(db.size) || off > size-n {
			return nil, io.ErrUnexpectedEOF
		}
		b := make([]byte, n)
		if !gpReadAt(src, b, off) {
			return nil, io.ErrUnexpectedEOF
		}
		return b, nil
	}
	return db, ""
}

func gpReadAt(src io.ReaderAt, dst []byte, off int64) bool {
	n, err := src.ReadAt(dst, off)
	return n == len(dst) && (err == nil || err == io.EOF)
}

// Tie a tile to the advertised grid and validate the stored image framing.
// A tile is raster sample evidence only. No pixels or features are inferred.
func (d *gpProbe) tile(name, kind string, srid int64, roots map[string]uint32) bool {
	var grid string
	if kind == "2d-gridded-coverage" {
		ext, metadata := roots["gpkg_extensions"], roots["gpkg_2d_gridded_coverage_ancillary"]
		if ext == 0 || metadata == 0 || !d.table(ext, func(row []gpField) bool {
			return len(row) >= 5 && row[0].text() == name && row[1].text() == "tile_data" && row[2].text() == "gpkg_2d_gridded_coverage"
		}) || !d.table(metadata, func(row []gpField) bool {
			if len(row) < 3 || row[1].text() != name {
				return false
			}
			grid = row[2].text()
			return grid == "float" || grid == "integer"
		}) {
			return false
		}
	}
	set, matrix := roots["gpkg_tile_matrix_set"], roots["gpkg_tile_matrix"]
	if set == 0 || matrix == 0 || !d.table(set, func(row []gpField) bool {
		if len(row) < 6 || row[0].text() != name {
			return false
		}
		id, ok := row[1].integer()
		return ok && id == srid
	}) {
		return false
	}
	return d.table(roots[name], func(row []gpField) bool {
		if len(row) < 5 || row[4].typ < 12 || row[4].typ%2 != 0 {
			return false
		}
		z, zOK := row[1].integer()
		x, xOK := row[2].integer()
		y, yOK := row[3].integer()
		if !zOK || !xOK || !yOK || z < 0 || x < 0 || y < 0 {
			return false
		}
		var dims [5]int64
		if !d.table(matrix, func(m []gpField) bool {
			if len(m) < 8 || m[0].text() != name {
				return false
			}
			for i := range dims {
				v, ok := m[i+1].integer()
				if !ok || v < 0 {
					return false
				}
				dims[i] = v
			}
			return z == dims[0] && x < dims[1] && y < dims[2]
		}) {
			return false
		}
		b := row[4].body
		if grid == "float" {
			return gpFloatTIFF(b, dims[3], dims[4])
		}
		if grid == "integer" && (len(b) < 26 || b[24] != 16 || b[25] != 0 || !bytes.HasPrefix(b, []byte("\x89PNG"))) {
			return false
		}
		return gpTileImage(b, dims[3], dims[4])
	})
}

// Read dimensions only and check final markers. Do not decompress images.
func gpTileImage(b []byte, w, h int64) bool {
	if w <= 0 || h <= 0 {
		return false
	}
	if bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")) {
		cfg, err := png.DecodeConfig(bytes.NewReader(b))
		return err == nil && int64(cfg.Width) == w && int64(cfg.Height) == h && gpPNGChunks(b[8:])
	}
	if bytes.HasPrefix(b, []byte("\xff\xd8")) && bytes.HasSuffix(b, []byte("\xff\xd9")) {
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(b))
		return err == nil && int64(cfg.Width) == w && int64(cfg.Height) == h
	}
	return false
}

func gpPNGChunks(b []byte) bool {
	hasData := false
	for len(b) >= 12 {
		n := gpBE.Uint32(b)
		if uint64(n) > uint64(len(b)-12) || crc32.ChecksumIEEE(b[4:8+n]) != gpBE.Uint32(b[8+n:]) {
			return false
		}
		switch string(b[4:8]) {
		case "IDAT":
			hasData = hasData || n > 0
		case "IEND":
			return hasData && n == 0 && len(b) == 12
		}
		b = b[n+12:]
	}
	return false
}

// Validate a single-band 32-bit IEEE floating-point coverage tile. Limit
// this probe to classic TIFF with one directory and one complete strip.
func gpFloatTIFF(b []byte, w, h int64) bool {
	if len(b) < 14 || w <= 0 || h <= 0 || w > 4096 || h > 4096 {
		return false
	}
	var order binary.ByteOrder
	switch string(b[:4]) {
	case "II*\x00":
		order = binary.LittleEndian
	case "MM\x00*":
		order = binary.BigEndian
	default:
		return false
	}
	dir := uint64(order.Uint32(b[4:]))
	if dir < 8 || dir > uint64(len(b)-6) {
		return false
	}
	n := uint64(order.Uint16(b[dir:]))
	end := dir + 2 + 12*n
	if n > 128 || end > uint64(len(b)-4) || order.Uint32(b[end:]) != 0 {
		return false
	}
	fields := map[uint16]uint32{}
	for i := dir + 2; i < end; i += 12 {
		entry := b[i:]
		tag := order.Uint16(entry)
		switch tag {
		case 256, 257, 258, 259, 262, 273, 277, 278, 279, 284, 317, 339:
		default:
			continue
		}
		if _, duplicate := fields[tag]; duplicate || order.Uint32(entry[4:]) != 1 {
			return false
		}
		switch order.Uint16(entry[2:]) {
		case 3:
			fields[tag] = uint32(order.Uint16(entry[8:]))
		case 4:
			fields[tag] = order.Uint32(entry[8:])
		default:
			return false
		}
	}
	if fields[256] != uint32(w) || fields[257] != uint32(h) || fields[258] != 32 ||
		fields[262] != 1 || fields[277] != 1 || fields[278] < uint32(h) || fields[339] != 3 {
		return false
	}
	if v, ok := fields[284]; ok && v != 1 {
		return false
	}
	if v, ok := fields[317]; ok && v != 1 && v != 3 {
		return false
	}
	start, count := uint64(fields[273]), uint64(fields[279])
	if start < 8 || count == 0 || start+count > uint64(len(b)) || start < end+4 && start+count > dir {
		return false
	}
	switch fields[259] {
	case 1:
		return count == uint64(4*w*h)
	case 5:
		return gpLZWLength(b[start:start+count], int(4*w*h))
	}
	return false
}

// TIFF LZW uses MSB-first codes and early width changes. Track dictionary
// lengths to verify the strip size and end code without expanding pixels.
func gpLZWLength(b []byte, want int) bool {
	var lengths [4096]int
	var bits uint32
	width, nbits, next, prev := 9, 0, 258, 0
	if len(b) < 2 || b[0] != 128 || b[1]&128 != 0 {
		return false
	}
	for {
		for nbits < width {
			if len(b) == 0 {
				return false
			}
			bits = bits<<8 | uint32(b[0])
			b = b[1:]
			nbits += 8
		}
		nbits -= width
		code := int(bits>>nbits) & ((1 << width) - 1)
		var size int
		switch {
		case code == 256:
			width, next, prev = 9, 258, 0
			continue
		case code == 257:
			return want == 0 && len(b) == 0 && bits&((1<<nbits)-1) == 0
		case code < 256:
			size = 1
		case code < next:
			size = lengths[code]
		case code == next && prev > 0:
			size = prev + 1
		default:
			return false
		}
		want -= size
		if want < 0 {
			return false
		}
		if prev > 0 && next < len(lengths) {
			lengths[next] = prev + 1
			next++
			if width < 12 && next+1 == 1<<width {
				width++
			}
		}
		prev = size
	}
}
