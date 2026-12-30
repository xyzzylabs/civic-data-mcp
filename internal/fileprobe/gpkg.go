package fileprobe

import (
	"encoding/binary"
	"math"
	"strings"
	"unicode/utf8"
)

// GeoPackage checks up to 2 MiB of a SQLite GeoPackage without fetching data.
// A positive count means one complete observed feature or attribute record.
// It is neither the table size nor validation of the full geometry or file.
func GeoPackage(data []byte) (string, int, string) {
	return GeoPackagePages(data, nil)
}

// GeoPackagePages accepts up to 2 MiB already in memory. With an
// optional page reader it accepts 128 KiB and up to six additional
// distinct pages instead, with a 512 KiB total byte budget.
// The caller must enforce exact byte ranges and a stable source version.
// No SQLite engine, SQL statements, filenames or source URLs are involved.
func GeoPackagePages(prefix []byte, fetch func(offset, length int64) ([]byte, error)) (level string, count int, reason string) {
	if len(prefix) < 100 || len(prefix) > 2<<20 || fetch != nil && len(prefix) > 128<<10 || string(prefix[:16]) != "SQLite format 3\x00" {
		return "review", 0, "invalid_sqlite_header"
	}
	db := gpHeader(prefix, 0)
	if db == nil {
		return "review", 0, "invalid_geopackage_header"
	}
	state := db.inspect()
	if db.missing && !db.broken && state == "" && fetch != nil {
		db.fetch = fetch
		db.missing = false
		state = db.inspect()
	}
	return db.result(state)
}

func gpHeader(prefix []byte, expected int64) *gpProbe {
	size := int(gpBE.Uint16(prefix[16:]))
	if size == 1 {
		size = 65536
	}
	pages := gpBE.Uint32(prefix[28:])
	usable := size - int(prefix[20])
	app := string(prefix[68:72])
	if size < 512 || size&(size-1) != 0 || expected == 0 && len(prefix) < size || usable < 480 || pages < 2 || pages == 0xffffffff ||
		int64(pages)*int64(size) < int64(len(prefix)) ||
		expected != 0 && int64(pages)*int64(size) != expected ||
		prefix[18] < 1 || prefix[18] > 2 || prefix[19] < 1 || prefix[19] > 2 ||
		string(prefix[21:24]) != "\x40\x20\x20" || gpBE.Uint32(prefix[56:]) != 1 ||
		(app != "GPKG" && app != "GP10" && app != "GP11") {
		return nil
	}
	return &gpProbe{prefix: prefix, size: size, usable: usable, pages: pages, extra: map[uint32][]byte{}, maxExtra: 6}
}

func (db *gpProbe) result(state string) (string, int, string) {
	switch {
	case db.broken:
		return "review", 0, "invalid_geopackage_tree"
	case state != "":
		return "rows", 1, state
	case db.missing:
		return "structure", 0, "geopackage_page_unavailable"
	default:
		return "structure", 0, "geopackage_no_observed_record"
	}
}

var gpBE = binary.BigEndian

type gpProbe struct {
	prefix          []byte
	size, usable    int
	pages           uint32
	fetch           func(int64, int64) ([]byte, error)
	extra           map[uint32][]byte
	broken, missing bool
	owners          map[uint32]uint32
	budget          int
	maxExtra        int
	randomAccess    bool
	cells           int
}

func (d *gpProbe) page(n uint32) []byte {
	if n == 0 || n > d.pages {
		d.broken = true
		return nil
	}
	off := int64(n-1) * int64(d.size)
	if off+int64(d.size) <= int64(len(d.prefix)) {
		return d.prefix[off : off+int64(d.usable)]
	}
	if b, seen := d.extra[n]; seen {
		return b
	}
	if d.fetch != nil && len(d.extra) < d.maxExtra && off >= int64(len(d.prefix)) {
		d.extra[n] = nil
		b, err := d.fetch(off, int64(d.size))
		if err == nil && len(b) == d.size {
			d.extra[n] = b[:d.usable]
			return d.extra[n]
		}
	}
	d.missing = true
	return nil
}

// SQLite varints store seven bits per byte except for the ninth byte.
func gpInt(b []byte) (uint64, int) {
	var x uint64
	for i, v := range b {
		if i == 8 {
			return x<<8 | uint64(v), 9
		}
		x = x<<7 | uint64(v&127)
		if v < 128 {
			return x, i + 1
		}
	}
	return 0, 0
}

type gpField struct {
	typ  uint64
	body []byte
}

func (f gpField) text() string {
	if f.typ >= 13 && f.typ%2 == 1 && utf8.Valid(f.body) {
		return string(f.body)
	}
	return ""
}

func (f gpField) integer() (int64, bool) {
	if f.typ == 8 || f.typ == 9 {
		return int64(f.typ - 8), true
	}
	if f.typ < 1 || f.typ > 6 {
		return 0, false
	}
	x := int64(int8(f.body[0]))
	for _, v := range f.body[1:] {
		x = x<<8 | int64(v)
	}
	return x, true
}

func (f gpField) number() (float64, bool) {
	if f.typ == 7 && len(f.body) == 8 {
		n := math.Float64frombits(gpBE.Uint64(f.body))
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
	}
	n, ok := f.integer()
	return float64(n), ok
}

func gpRecord(b []byte) []gpField {
	header, i := gpInt(b)
	if i == 0 || header <= uint64(i) || header > uint64(len(b)) {
		return nil
	}
	hdr, body := b[i:header], b[header:]
	var fields []gpField
	for len(hdr) > 0 {
		typ, n := gpInt(hdr)
		if n == 0 || typ == 10 || typ == 11 || len(fields) >= 2000 {
			return nil
		}
		hdr = hdr[n:]
		var size uint64
		if typ >= 12 {
			size = (typ - 12) / 2
		} else {
			size = [...]uint64{0, 1, 2, 3, 4, 6, 8, 8, 0, 0}[typ]
		}
		if size > uint64(len(body)) {
			return nil
		}
		fields = append(fields, gpField{typ, body[:size]})
		body = body[size:]
	}
	if len(body) != 0 {
		return nil
	}
	return fields
}

// SQLite table leaves keep either the full payload or a local fragment
// followed by a four-byte reference to an overflow chain. Accept a split
// record only after recovering the entire chain within the same page cap.
func (d *gpProbe) payload(cell []byte, length uint64, root uint32, seen map[uint32]bool) []byte {
	if length > uint64(len(d.prefix)+d.maxExtra*d.size) {
		if d.randomAccess {
			d.missing = true
		}
		return nil
	}
	n := int(length)
	d.budget -= n
	if d.budget < 0 {
		d.missing = true
		return nil
	}
	limit := d.usable - 35
	if n <= limit {
		if n > len(cell) {
			d.broken = true
			return nil
		}
		return cell[:n]
	}
	minimum := (d.usable-12)*32/255 - 23
	local := minimum + (n-minimum)%(d.usable-4)
	if local > limit {
		local = minimum
	}
	if local+4 > len(cell) {
		d.broken = true
		return nil
	}
	out := make([]byte, n)
	copy(out, cell[:local])
	next := gpBE.Uint32(cell[local:])
	for local < n {
		if seen[next] || (d.owners[next] != 0 && d.owners[next] != root) {
			d.broken = true
			return nil
		}
		seen[next] = true
		d.owners[next] = root
		page := d.page(next)
		if page == nil {
			return nil
		}
		next = gpBE.Uint32(page)
		local += copy(out[local:], page[4:])
	}
	if next != 0 {
		d.broken = true
		return nil
	}
	return out
}

func (d *gpProbe) table(root uint32, visit func([]gpField) bool) bool {
	return d.tableWithID(root, func(_ int64, row []gpField) bool { return visit(row) })
}

func (d *gpProbe) tableWithID(root uint32, visit func(int64, []gpField) bool) bool {
	seen := map[uint32]bool{}
	var walk func(uint32, int) bool
	walk = func(id uint32, depth int) bool {
		if d.randomAccess && (d.missing || d.cells <= 0 || d.budget <= 0) {
			d.missing = true
			return false
		}
		if d.broken {
			return false
		}
		if depth > 20 || seen[id] || (d.owners[id] != 0 && d.owners[id] != root) {
			d.broken = true
			return false
		}
		d.owners[id] = root
		seen[id] = true
		page := d.page(id)
		if page == nil {
			return false
		}
		// Limit repeated metadata scans and work on malformed overlapping cells.
		d.budget -= len(page)
		if d.budget < 0 {
			d.missing = true
			return false
		}
		h := 0
		if id == 1 {
			h = 100
		}
		inner := page[h] == 5
		if !inner && page[h] != 13 {
			d.broken = true
			return false
		}
		n := int(gpBE.Uint16(page[h+3:]))
		low := int(gpBE.Uint16(page[h+5:]))
		if low == 0 {
			low = 65536
		}
		start := h + 8
		if inner {
			start += 4
		}
		if start+2*n > low || low > len(page) {
			d.broken = true
			return false
		}
		coords := map[int]bool{}
		for i := 0; i < n && !d.broken; i++ {
			if d.randomAccess {
				d.cells--
				if d.missing || d.cells < 0 || d.budget <= 0 {
					d.missing = true
					return false
				}
			}
			offset := int(gpBE.Uint16(page[start+2*i:]))
			if offset < low || offset >= len(page) || coords[offset] {
				d.broken = true
				return false
			}
			coords[offset] = true
			cell := page[offset:]
			if inner {
				if len(cell) < 5 {
					d.broken = true
					return false
				}
				if walk(gpBE.Uint32(cell), depth+1) {
					return true
				}
				continue
			}
			length, k := gpInt(cell)
			id, m := gpInt(cell[k:])
			if k == 0 || m == 0 {
				d.broken = true
				return false
			}
			payload := d.payload(cell[k+m:], length, root, seen)
			if payload == nil {
				continue
			}
			row := gpRecord(payload)
			if row == nil {
				d.broken = true
				return false
			}
			if visit(int64(id), row) {
				return true
			}
		}
		return !d.broken && inner && walk(gpBE.Uint32(page[h+8:]), depth+1)
	}
	return walk(root, 0)
}

func (d *gpProbe) schema() (map[string]uint32, map[string]string) {
	d.owners = make(map[uint32]uint32)
	d.budget = 2 << 20
	if d.randomAccess {
		d.budget = 2 * gpReadBudget
		d.cells = 1 << 17
	}
	roots := map[string]uint32{}
	ddl := map[string]string{}
	d.table(1, func(row []gpField) bool {
		if len(row) != 5 || row[0].text() != "table" {
			return false
		}
		name := row[1].text()
		root, ok := row[3].integer()
		if !ok || root == 0 {
			return false
		}
		if root < 2 || root > int64(d.pages) || name == "" || name != row[2].text() ||
			roots[name] != 0 || d.owners[uint32(root)] != 0 {
			d.broken = true
			return true
		}
		d.owners[uint32(root)] = uint32(root)
		roots[name] = uint32(root)
		ddl[name] = row[4].text()
		return false
	})
	return roots, ddl
}

func (d *gpProbe) inspect() string {
	roots, _ := d.schema()
	if roots["gpkg_contents"] == 0 || roots["gpkg_spatial_ref_sys"] == 0 {
		if !d.missing {
			d.broken = true
		}
		return ""
	}
	var selected string
	d.table(roots["gpkg_contents"], func(info []gpField) bool {
		if len(info) < 10 {
			return false
		}
		name, kind := info[0].text(), info[1].text()
		lower := strings.ToLower(name)
		if roots[name] == 0 || strings.HasPrefix(lower, "gpkg_") || strings.HasPrefix(lower, "sqlite_") || strings.HasPrefix(lower, "rtree_") {
			return false
		}
		var srid int64
		switch kind {
		case "features":
			var ok bool
			srid, ok = info[9].integer()
			geom := roots["gpkg_geometry_columns"]
			if !ok || geom == 0 || !d.table(geom, func(r []gpField) bool {
				if len(r) < 6 {
					return false
				}
				s, valid := r[3].integer()
				return valid && s == srid && r[0].text() == name && r[1].text() != "" && r[2].text() != ""
			}) {
				return false
			}
		case "attributes":
		case "tiles", "2d-gridded-coverage":
			s, ok := info[9].integer()
			if !d.randomAccess || !ok || !d.tile(name, kind, s, roots) {
				return false
			}
			selected = "geopackage_tile"
			return true
		default:
			return false
		}
		return d.table(roots[name], func(r []gpField) bool {
			for _, f := range r {
				if kind == "attributes" && f.typ != 0 {
					selected = "geopackage_attribute"
					return true
				}
				if kind == "features" && f.typ >= 12 && f.typ%2 == 0 && gpGeometry(f.body, srid) {
					selected = "geopackage_feature"
					return true
				}
			}
			return false
		})
	})
	return selected
}

// Check the GeoPackageBinary header, SRS and WKB framing, not topology.
func gpGeometry(b []byte, srid int64) bool {
	if len(b) < 8 || string(b[:2]) != "GP" || b[2] != 0 || b[3]&0xf0 != 0 {
		return false
	}
	env := int(b[3]>>1) & 7
	if env > 4 {
		return false
	}
	var order binary.ByteOrder = gpBE
	if b[3]&1 != 0 {
		order = binary.LittleEndian
	}
	if int64(int32(order.Uint32(b[4:]))) != srid {
		return false
	}
	start := 8 + [...]int{0, 32, 48, 48, 64}[env]
	if len(b) < start+9 || b[start] > 1 {
		return false
	}
	return gpWKB(b[start:], 0, 0) == len(b)-start
}

// Verify the byte lengths of core WKB shapes, including nested collections.
// Unsupported extensions or incomplete shapes cannot establish a feature.
func gpWKB(b []byte, expected uint32, depth int) int {
	return gpShape(b, expected, depth, false)
}

// Extraction validates coordinate values in addition to the original
// sample's framing check. Replay must preserve the older acceptance test.
func gpShape(b []byte, expected uint32, depth int, coordinates bool) int {
	if len(b) < 9 || b[0] > 1 || depth > 16 {
		return 0
	}
	var order binary.ByteOrder = gpBE
	if b[0] == 1 {
		order = binary.LittleEndian
	}
	t := order.Uint32(b[1:])
	kind := t % 1000
	if t >= 4000 || kind < 1 || kind > 7 || (expected != 0 && kind != expected) {
		return 0
	}
	stride := [...]int{16, 24, 24, 32}[t/1000]
	if kind == 1 {
		if len(b) < 5+stride || coordinates && !gpFinite(b[5:5+stride], order) {
			return 0
		}
		return 5 + stride
	}
	n := order.Uint32(b[5:])
	if n == 0 {
		return 0
	}
	if kind == 2 {
		if n < 2 || uint64(n) > uint64((len(b)-9)/stride) {
			return 0
		}
		if coordinates && !gpFinite(b[9:9+int(n)*stride], order) {
			return 0
		}
		return 9 + int(n)*stride
	}
	pos := 9
	for i := uint32(0); i < n; i++ {
		if kind == 3 {
			if len(b)-pos < 4 {
				return 0
			}
			points := order.Uint32(b[pos:])
			pos += 4
			if points < 4 || uint64(points) > uint64((len(b)-pos)/stride) {
				return 0
			}
			if coordinates {
				ring := b[pos : pos+int(points)*stride]
				if !gpFinite(ring, order) {
					return 0
				}
				for _, i := range []int{0, 8} {
					if math.Float64frombits(order.Uint64(ring[i:])) != math.Float64frombits(order.Uint64(ring[len(ring)-stride+i:])) {
						return 0
					}
				}
			}
			pos += int(points) * stride
			continue
		}
		var child uint32
		if kind != 7 {
			child = kind - 3
		}
		size := gpShape(b[pos:], child, depth+1, coordinates)
		if size == 0 {
			return 0
		}
		pos += size
	}
	return pos
}

func gpFinite(b []byte, order binary.ByteOrder) bool {
	for len(b) > 0 {
		x := math.Float64frombits(order.Uint64(b))
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
		b = b[8:]
	}
	return true
}
