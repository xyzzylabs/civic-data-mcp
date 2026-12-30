package fileprobe

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// LayerSample carries the checked scalar projection and native geometry.
// SRIDs are database-local. EPSG is zero without a registered authority.
type LayerSample struct {
	Layer                      string
	Kind                       string
	SRID, EPSG                 int
	Stop                       string
	Columns                    []string
	Features                   []Feature
	Cells                      []RasterCell
	SourceBytes, DatabaseBytes int64
	SourceSHA                  string
}

func (s LayerSample) Count() int { return len(s.Features) + len(s.Cells) }

func gpEPSG(src io.ReaderAt, size int64, srid int) int {
	if srid <= 0 {
		return 0
	}
	db, _ := openGPProbe(src, size)
	if db == nil {
		return 0
	}
	roots, _ := db.schema()
	root := roots["gpkg_spatial_ref_sys"]
	if root == 0 || db.broken {
		return 0
	}
	// An unrelated schema page may be absent from a partial capture.
	db.missing = false
	code := 0
	db.tableWithID(root, func(id int64, fields []gpField) bool {
		if len(fields) < 5 {
			return false
		}
		ref, ok := fields[1].integer()
		if fields[1].typ == 0 {
			ref, ok = id, true
		}
		if !ok || ref != int64(srid) {
			return false
		}
		n, ok := fields[3].integer()
		if ok && n > 0 && n <= 999999 && strings.EqualFold(fields[2].text(), "EPSG") && fields[4].text() != "" && !strings.EqualFold(fields[4].text(), "undefined") {
			code = int(n)
		}
		return true
	})
	if db.broken || db.missing {
		return 0
	}
	return code
}

var errSample = errors.New("invalid or unsupported GeoPackage sample")

// ReadLayer returns a prefix of one layer in source order. The caller chooses
// raster or vector explicitly so an unsupported layer never triggers fallback.
func ReadLayer(src io.ReaderAt, size int64, name string, raster bool, limit int) (LayerSample, error) {
	var s LayerSample
	if raster {
		a, e := ExtractRaster(src, size, name, limit)
		if e != nil {
			return s, e
		}
		s.Layer, s.SRID, s.Kind, s.Stop, s.Cells = a.Layer, a.SRID, "raster", a.Stop, a.Cells
		s.Columns = []string{"value"}
	} else {
		a, e := ExtractFeatures(src, size, name, limit)
		if e != nil {
			return s, e
		}
		s.Layer, s.SRID, s.Kind, s.Stop, s.Features, s.Columns = a.Layer, a.SRID, "features", a.Stop, a.Features, a.Columns
		if a.GeometryColumn == "" {
			s.Kind = "attributes"
		}
	}
	s.DatabaseBytes = size
	s.EPSG = gpEPSG(src, size, s.SRID)
	return s, nil
}

// The envelope pins a complete response or prefix separately from the compact
// sample. Page blocks are aligned to the minimum SQLite page size. Requests
// outside the retained prefix are unavailable, never padded with synthetic data.
type layerPages struct {
	Schema   string `json:"schema"`
	Layer    string `json:"layer"`
	Raster   bool   `json:"raster"`
	Limit    int    `json:"limit"`
	Database int64  `json:"database_bytes"`
	Retained int64  `json:"source_bytes"`
	SHA      string `json:"source_sha256"`
	Blocks   []byte `json:"blocks"`
}

func CaptureLayer(src io.ReaderAt, size, retained int64, sha, name string, raster bool, limit int) ([]byte, LayerSample, error) {
	if src == nil || retained < 1024 || retained > size || !snapshot.DigestPattern.MatchString(sha) {
		return nil, LayerSample{}, errSample
	}
	pages := gpStoredPages{}
	const maxBlocks = (12<<20)/520 - 4
	var exceeded bool
	read := gpSampleRead(func(p []byte, off int64) (int, error) {
		if len(p)%512 != 0 || off%512 != 0 || off < 0 || off > retained-int64(len(p)) || !gpReadAt(src, p, off) {
			return 0, io.ErrUnexpectedEOF
		}
		for i := 0; i < len(p); i += 512 {
			k := off + int64(i)
			block := p[i : i+512]
			if prior, ok := pages[k]; ok {
				if !bytes.Equal(prior, block) {
					exceeded = true
					return 0, errSample
				}
			} else {
				if len(pages) >= maxBlocks {
					exceeded = true
					return 0, errSample
				}
				pages[k] = bytes.Clone(block)
			}
		}
		return len(p), nil
	})
	s, err := ReadLayer(read, size, name, raster, limit)
	if err != nil || s.Count() == 0 || exceeded {
		return nil, LayerSample{}, errSample
	}
	s.SourceBytes, s.SourceSHA = retained, sha
	b := layerPages{"layer-pages/v1", s.Layer, raster, limit, size, retained, sha, make([]byte, 0, len(pages)*520)}
	for _, off := range slices.Sorted(maps.Keys(pages)) {
		b.Blocks = gpBE.AppendUint64(b.Blocks, uint64(off))
		b.Blocks = append(b.Blocks, pages[off]...)
	}
	raw, err := json.Marshal(b)
	if err != nil || len(raw) > 16<<20 {
		return nil, LayerSample{}, errSample
	}
	return raw, s, nil
}

// ReplayLayer requires exactly the blocks selected by the operator's query.
// The source digest remains an operator assertion until verified against the
// original bytes. Resource inventories independently pin the whole envelope.
func ReplayLayer(raw []byte) (LayerSample, error) {
	var b layerPages
	if len(raw) > 16<<20 || json.Unmarshal(raw, &b) != nil || b.Schema != "layer-pages/v1" || len(b.Blocks)%520 != 0 || len(b.Blocks) == 0 {
		return LayerSample{}, errSample
	}
	pages := gpStoredPages{}
	for i := 0; i < len(b.Blocks); i += 520 {
		off := int64(gpBE.Uint64(b.Blocks[i:]))
		if off < 0 || off%512 != 0 || pages[off] != nil {
			return LayerSample{}, errSample
		}
		pages[off] = b.Blocks[i+8 : i+520]
	}
	check, s, err := CaptureLayer(pages, b.Database, b.Retained, b.SHA, b.Layer, b.Raster, b.Limit)
	if err != nil || !bytes.Equal(raw, check) {
		return LayerSample{}, errSample
	}
	return s, nil
}
