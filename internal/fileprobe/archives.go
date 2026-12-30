package fileprobe

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"encoding/csv"
	"encoding/xml"
	"hash/crc32"
	"io"
	"io/fs"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/payloadcheck"
)

const archiveWindow = 128 << 10

// Archive reads a bounded sample. A row is evidence for one member only.
// No extraction, recursive archives, path lookups or payload echoes.
func Archive(data []byte, kind string, complete bool) (level string, count int, reason string) {
	if len(data) > 2<<20 || (!complete && len(data) > archiveWindow) {
		return "review", 0, "archive_input_limit"
	}
	switch kind {
	case "7z", "application/x-7z-compressed":
		return sevenHeader(data, complete)
	case "shp":
		if !bytes.HasPrefix(data, []byte("PK\x03\x04")) {
			return shapeRecord(data, complete)
		}
	case "zip", "kmz", "gtfs":
	default:
		return "review", 0, "unsupported_archive"
	}
	if complete {
		// The zero-entry ZIP consists only of its end record and comment.
		if len(data) >= 22 && bytes.Equal(data[:20], []byte("PK\x05\x06"+strings.Repeat("\x00", 16))) && int(binary.LittleEndian.Uint16(data[20:])) == len(data)-22 {
			return "empty", 0, "empty_zip"
		}
		check := payloadcheck.Check(data, "zip", true, nil)
		if !check.Valid {
			return "review", 0, check.Reasons[0]
		}
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return "review", 0, "invalid_zip_directory"
		}
		// Even with the directory and checksums verified, sample only the
		// leading records within a single shared expansion budget.
		left := archiveWindow
		if !slices.ContainsFunc(z.File, func(f *zip.File) bool {
			return !f.FileInfo().IsDir() && archiveCandidate(kind, path.Ext(strings.ToLower(f.Name)))
		}) {
			return "review", 0, "archive_kind_mismatch"
		}
		missingTimes := kind == "gtfs" && !slices.ContainsFunc(z.File, func(f *zip.File) bool {
			return strings.ToLower(path.Base(f.Name)) == "stop_times.txt" && f.UncompressedSize64 > 0
		})
		for i, f := range z.File {
			if i >= 8 || left == 0 {
				break
			}
			if f.FileInfo().IsDir() {
				continue
			}
			rd, err := f.Open()
			if err != nil {
				return "review", 0, "zip_integrity"
			}
			body, err := io.ReadAll(io.LimitReader(rd, int64(left)))
			rd.Close()
			if err != nil {
				return "review", 0, "zip_integrity"
			}
			left -= len(body)
			if n, why := archiveRecord(body, kind, f.Name, uint64(len(body)) == f.UncompressedSize64); n > 0 {
				if missingTimes {
					return "rows", n, "zip_gtfs_records_without_stop_times"
				}
				return "rows", n, why
			}
		}
		return "structure", 0, "zip_checked_no_sample"
	}
	// A range lacks a central directory. Walk only consecutive local headers
	// with known boundaries. Never search compressed bytes for member names.
	left := archiveWindow
	for i := 0; i < 8 && left > 0; i++ {
		if len(data) < 30 || !bytes.HasPrefix(data, []byte("PK\x03\x04")) {
			if i > 0 {
				break
			}
			return "review", 0, "missing_zip_header"
		}
		name, body, whole, next, err := localMember(data, left)
		if err != "" {
			return "review", 0, err
		}
		left -= len(body)
		if n, why := archiveRecord(body, kind, name, whole); n > 0 {
			return "rows", n, why
		}
		if next == 0 {
			break
		}
		data = data[next:]
	}
	return "structure", 0, "zip_header_only"
}

// localMember returns next=0 when the end of the current member cannot
// be verified within the prefix. Only signed, size-checked descriptors bound
// stored data with unknown length. Deflate streams are self-delimiting.
func localMember(data []byte, left int) (name string, body []byte, whole bool, next int, reason string) {
	le := binary.LittleEndian
	flags, method := le.Uint16(data[6:]), le.Uint16(data[8:])
	stored := method == zip.Store
	n, extra := int(le.Uint16(data[26:])), int(le.Uint16(data[28:]))
	start := 30 + n + extra
	if le.Uint16(data[4:]) < 10 || flags & ^uint16(0x080e) != 0 || (!stored && method != zip.Deflate) || n == 0 || n > 512 || start > len(data) {
		return "", nil, false, 0, "invalid_zip_header"
	}
	name = string(data[30 : 30+n])
	// Legacy ZIP member labels need not be UTF-8. For an unflagged
	// flat name, inspect only its ASCII suffix. Preserve every ASCII
	// path delimiter and control for validation. Never use a filesystem
	// name, guess a code page or relax validation of flagged UTF-8.
	if flags&0x800 == 0 && !utf8.ValidString(name) && !strings.Contains(name, "/") {
		name = strings.ToValidUTF8(name, "_")
	}
	clean := strings.TrimSuffix(name, "/")
	if clean == "." || !fs.ValidPath(clean) || strings.ContainsAny(clean, ":\\") || strings.IndexFunc(clean, unicode.IsControl) >= 0 {
		return "", nil, false, 0, "unsafe_zip_member"
	}
	src := data[start:]
	c, u := le.Uint32(data[18:]), le.Uint32(data[22:])
	descriptor := flags&8 != 0
	// ZIP64 sizes require additional metadata beyond this sampling contract.
	if c == 0xffffffff || u == 0xffffffff {
		return name, nil, false, 0, ""
	}
	if !descriptor {
		if stored && c != u || !stored && c == 0 {
			return "", nil, false, 0, "invalid_zip_sizes"
		}
		src = src[:min(uint32(len(src)), c)]
	} else if stored {
		n := bytes.Index(src, []byte("PK\x07\x08"))
		if n < 0 || len(src)-n < 16 || le.Uint32(src[n+8:]) != uint32(n) || le.Uint32(src[n+12:]) != uint32(n) {
			return name, nil, false, 0, ""
		}
		src, u = src[:n], uint32(n)
	}
	used := len(src)
	if stored {
		body = src[:min(left, len(src))]
		if uint32(len(body)) != u {
			return name, body, false, 0, ""
		}
	} else {
		r := bytes.NewReader(src)
		z := flate.NewReader(r)
		b, err := io.ReadAll(io.LimitReader(z, int64(left)+1))
		z.Close()
		if !descriptor && uint32(len(b)) > u {
			return "", nil, false, 0, "invalid_zip_sizes"
		}
		if err == io.ErrUnexpectedEOF && (descriptor || uint32(len(src)) < c) {
			return name, b[:min(len(b), left)], false, 0, ""
		}
		if err != nil {
			return "", nil, false, 0, "invalid_deflate_stream"
		}
		if len(b) > left {
			return name, b[:left], false, 0, ""
		}
		used -= r.Len()
		body = b
	}
	end := start + used
	crc := le.Uint32(data[14:])
	if descriptor {
		if bytes.HasPrefix(data[end:], []byte("PK\x07\x08")) {
			end += 4
		}
		if len(data)-end < 12 {
			return name, body, false, 0, ""
		}
		crc, c, u = le.Uint32(data[end:]), le.Uint32(data[end+4:]), le.Uint32(data[end+8:])
		end += 12
	}
	if c != uint32(used) || u != uint32(len(body)) || crc32.ChecksumIEEE(body) != crc {
		return "", nil, false, 0, "zip_member_integrity"
	}
	if strings.HasSuffix(name, "/") && len(body) > 0 {
		return "", nil, false, 0, "invalid_zip_directory_entry"
	}
	return name, body, true, end, ""
}

func archiveCandidate(kind, ext string) bool {
	switch kind {
	case "kmz":
		return ext == ".kml"
	case "shp":
		return ext == ".dbf" || ext == ".shp"
	case "gtfs":
		return ext == ".txt"
	default:
		return true
	}
}

func archiveRecord(data []byte, kind, name string, whole bool) (int, string) {
	if len(data) == 0 || strings.HasSuffix(name, "/") {
		return 0, ""
	}
	base := strings.ToLower(path.Base(name))
	ext := path.Ext(base)
	if !archiveCandidate(kind, ext) {
		return 0, ""
	}
	switch ext {
	case ".shp":
		if level, n, _ := shapeRecord(data, whole); level == "rows" {
			return n, "zip_shape_record"
		}
	case ".dbf":
		if dbfRow(data) {
			return 1, "zip_dbf_record"
		}
	case ".kml":
		if kmlRow(data) {
			return 1, "zip_kml_placemark"
		}
	case ".csv", ".tsv", ".txt":
		if ext == ".txt" && !gtfsColumns(base, data) {
			return 0, ""
		}
		if level, n, _ := Records(data, "csv", whole); level == "rows" {
			if ext == ".txt" {
				return n, "zip_gtfs_records"
			}
			return n, "zip_csv_records"
		}
	case ".geojson", ".json":
		if level, n, _ := Records(data, ext[1:], whole); level == "rows" {
			return n, "zip_json_records"
		}
	}
	return 0, ""
}

func sevenHeader(data []byte, complete bool) (string, int, string) {
	le := binary.LittleEndian
	if len(data) < 32 || !bytes.HasPrefix(data, []byte("7z\xbc\xaf\x27\x1c\x00")) || crc32.ChecksumIEEE(data[12:32]) != le.Uint32(data[8:]) {
		return "review", 0, "invalid_7z_header"
	}
	offset, size := le.Uint64(data[12:]), le.Uint64(data[20:])
	if size == 0 || offset > math.MaxInt64-32 || size > math.MaxInt64-32-offset {
		return "review", 0, "invalid_7z_offset"
	}
	end := 32 + offset + size
	if complete && end != uint64(len(data)) {
		return "review", 0, "invalid_7z_length"
	}
	if end <= uint64(len(data)) && crc32.ChecksumIEEE(data[32+offset:end]) != le.Uint32(data[28:]) {
		return "review", 0, "invalid_7z_directory_crc"
	}
	return "structure", 0, "7z_header_only"
}

func dbfRow(data []byte) bool {
	le := binary.LittleEndian
	if len(data) < 65 || !slices.Contains([]byte{3, 4, 0x30, 0x83, 0x8b}, data[0]) || le.Uint32(data[4:]) == 0 {
		return false
	}
	start, width := int(le.Uint16(data[8:])), int(le.Uint16(data[10:]))
	if start < 65 || start%32 != 1 || width < 2 || start+width > len(data) || data[start-1] != 13 || data[start] != ' ' {
		return false
	}
	size := 1
	for i := 32; i < start-1; i += 32 {
		if data[i] == 0 || data[i+16] == 0 || !strings.ContainsRune("CDFLMNBITOGY", rune(data[i+11])) {
			return false
		}
		size += int(data[i+16])
	}
	return size == width && len(bytes.Trim(data[start+1:start+width], " \x00")) > 0
}

func gtfsColumns(base string, data []byte) bool {
	wanted := map[string][]string{
		"agency.txt":         {"agency_name", "agency_url", "agency_timezone"},
		"stops.txt":          {"stop_id", "stop_name"},
		"routes.txt":         {"route_id", "route_type"},
		"trips.txt":          {"route_id", "service_id", "trip_id"},
		"stop_times.txt":     {"trip_id", "stop_sequence"},
		"calendar.txt":       {"service_id", "monday", "start_date", "end_date"},
		"calendar_dates.txt": {"service_id", "date", "exception_type"},
		"shapes.txt":         {"shape_id", "shape_pt_lat", "shape_pt_lon", "shape_pt_sequence"},
		"frequencies.txt":    {"trip_id", "start_time", "end_time", "headway_secs"},
		"transfers.txt":      {"from_stop_id", "to_stop_id", "transfer_type"},
	}[base]
	if len(wanted) == 0 {
		return false
	}
	line, _, ok := bytes.Cut(data, []byte("\n"))
	if !ok || len(line) > 4096 {
		return false
	}
	header, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(line, []byte("\xef\xbb\xbf")))).Read()
	if err != nil {
		return false
	}
	for _, k := range wanted {
		if !slices.Contains(header, k) {
			return false
		}
	}
	return true
}

func kmlRow(data []byte) bool {
	d := xml.NewDecoder(bytes.NewReader(data))
	depth, placemark := 0, 0
	valid := false
	for {
		t, err := d.Token()
		if err != nil {
			return false
		}
		switch v := t.(type) {
		case xml.StartElement:
			depth++
			if depth > 64 || depth == 1 && v.Name.Local != "kml" {
				return false
			}
			if v.Name.Local == "Placemark" {
				placemark = depth
				valid = false
			}
			if placemark != 0 && v.Name.Local == "coordinates" {
				var s string
				if d.DecodeElement(&s, &v) != nil {
					return false
				}
				depth--
				fields := strings.Fields(s)
				if len(fields) == 0 {
					return false
				}
				for _, point := range fields {
					parts := strings.SplitN(point, ",", 4)
					if len(parts) < 2 || len(parts) > 3 {
						return false
					}
					for i, part := range parts {
						value, err := strconv.ParseFloat(part, 64)
						if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || i == 0 && math.Abs(value) > 180 || i == 1 && math.Abs(value) > 90 {
							return false
						}
					}
				}
				valid = true
			}
		case xml.EndElement:
			if depth == placemark {
				if valid {
					return true
				}
				placemark = 0
			}
			depth--
		case xml.Directive:
			return false
		}
	}
}

// The shapefile header and record lengths are in big-endian 16-bit words,
// while the shape type and geometry are little-endian. Require the complete
// first record. A header or a truncated polygon is never an observation.
func shapeRecord(data []byte, complete bool) (string, int, string) {
	le, be := binary.LittleEndian, binary.BigEndian
	if len(data) < 100 || be.Uint32(data) != 9994 || le.Uint32(data[28:]) != 1000 {
		return "review", 0, "invalid_shape_header"
	}
	size := int64(be.Uint32(data[24:])) * 2
	t := le.Uint32(data[32:])
	if !slices.Contains([]uint32{0, 1, 3, 5, 8, 11, 13, 15, 18, 21, 23, 25, 28, 31}, t) || size < 100 || size < int64(len(data)) || complete && size != int64(len(data)) {
		return "review", 0, "invalid_shape_header"
	}
	if len(data) == 100 && complete {
		return "empty", 0, "empty_shape"
	}
	if size < 112 && size != 100 {
		return "review", 0, "invalid_shape_record"
	}
	if len(data) < 108 {
		return "structure", 0, "shape_header_only"
	}
	n := int64(be.Uint32(data[104:])) * 2
	if be.Uint32(data[100:]) != 1 || n < 4 || n+108 > size {
		return "review", 0, "invalid_shape_record"
	}
	if n+108 > int64(len(data)) {
		return "structure", 0, "partial_shape_record"
	}
	b := data[108 : 108+n]
	actual := le.Uint32(b)
	if actual == 0 && n == 4 {
		return "structure", 0, "null_shape"
	}
	if actual != t {
		return "review", 0, "invalid_shape_record"
	}
	switch t {
	case 1, 11, 21:
		if n != map[uint32]int64{1: 20, 11: 36, 21: 28}[t] || !finiteXY(b[4:]) {
			return "review", 0, "invalid_shape_point"
		}
	case 3, 5, 8, 13, 15, 18, 23, 25, 28:
		if !shapeGeometry(b, t) {
			return "review", 0, "invalid_shape_geometry"
		}
	default:
		return "structure", 0, "unsupported_shape_record"
	}
	return "rows", 1, "shape_record"
}

func finiteXY(data []byte) bool {
	for len(data) >= 8 {
		v := math.Float64frombits(binary.LittleEndian.Uint64(data))
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
		data = data[8:]
	}
	return true
}

func shapeGeometry(data []byte, t uint32) bool {
	if len(data) < 40 || !finiteXY(data[4:36]) {
		return false
	}
	le := binary.LittleEndian
	n := int64(le.Uint32(data[36:]))
	start := int64(40)
	if t%10 != 8 {
		if len(data) < 44 {
			return false
		}
		parts := n
		n = int64(le.Uint32(data[40:]))
		start = 44 + parts*4
		if parts < 1 || parts > n || start+16*n > int64(len(data)) {
			return false
		}
		// Traverse part offsets backwards, using the next offset (or n)
		// as an exclusive bound. Every polygon ring must be closed.
		next := n
		for i := start - 4; i >= 44; i -= 4 {
			k := int64(le.Uint32(data[i:]))
			if next-k < 2 || i == 44 && k != 0 {
				return false
			}
			if t%10 == 5 {
				a, b := start+16*k, start+16*next
				if next-k < 4 || !bytes.Equal(data[a:a+16], data[b-16:b]) {
					return false
				}
			}
			next = k
		}
	}
	end := start + 16*n
	if n < 1 || end > int64(len(data)) || !finiteXY(data[start:]) {
		return false
	}
	if t >= 10 && t < 20 {
		end += 16 + 8*n
	}
	return end == int64(len(data)) || t >= 10 && end+16+8*n == int64(len(data))
}
