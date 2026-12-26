// Package orthophoto implements bounded ICGC Ortofoto Territorial WMS reads.
package orthophoto

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/publichttp"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

const (
	endpoint        = "https://geoserveis.icgc.cat/servei/catalunya/orto-territorial/wms?"
	capabilities    = endpoint + "REQUEST=GetCapabilities&VERSION=1.3.0&SERVICE=WMS"
	description     = "https://www.icgc.cat/ca/Geoinformacio-i-mapes/Geoinformacio-en-linia-Geoserveis/WMS-Ortoimatges/WMS-Ortofoto-Territorial"
	terms           = "https://www.icgc.cat/ca/LICGC/Informacio-publica/Transparencia/Reutilitzacio-de-la-informacio"
	license         = "https://creativecommons.org/licenses/by/4.0/"
	credit          = "ICGC, Ortofoto de Catalunya"
	crsMetres       = "EPSG:25831"
	crsDegrees      = "EPSG:4326"
	maxImages       = 6
	maxJPEG         = 20 << 20
	maxCapabilities = 1 << 20
	maxProbe        = 256 << 10
	probeSize       = 128
	epochRE         = "^[0-9]{4}(-[0-9]{4})?$"
)

var layers = regexp.MustCompile(`^ortofoto_(([0-9]{1,2}(\.[0-9])?(cm|m))_)?(color|blanc_i_negre)_([0-9]{4})(-([0-9]{4}))?$`)

type Area struct {
	BBox []float64 `json:"bbox" jsonschema:"[minX,minY,maxX,maxY] in Catalonia. Use longitude then latitude in EPSG:4326."`
	CRS  string    `json:"crs,omitempty" jsonschema:"Default EPSG:25831."`
}
type Search struct {
	Area
	Years   []int `json:"years,omitempty" jsonschema:"Up to 12 target years. Also selects mosaics intersecting a year."`
	Details bool  `json:"include_details,omitempty" jsonschema:"Also show individual resolution and year layers inside mosaics."`
	Limit   int   `json:"limit,omitempty"`
	Offset  int   `json:"offset,omitempty"`
	DryRun  bool  `json:"dry_run,omitempty"`
}
type Frame struct {
	Area
	Epoch  string `json:"epoch" jsonschema:"Exact layer period from search_orthophotos, for example 1983-1989 or 1990."`
	Layer  string `json:"layer,omitempty" jsonschema:"Optional published layer name for a specific resolution within the epoch."`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}
type Request struct {
	Frame
	DryRun  bool `json:"dry_run,omitempty"`
	Refresh bool `json:"refresh,omitempty" jsonschema:"Read the publisher again even when a verified identical request was saved."`
}
type Compare struct {
	IDs []string `json:"capture_ids" jsonschema:"Two to six saved captures of the same frame at distinct epochs."`
}

func fail(code, detail string) error { return &snapshot.Error{Code: code, Message: detail} }
func invalid(detail string) error    { return fail("invalid_request", detail) }

func (a *Area) validate() error {
	if a.CRS == "" {
		a.CRS = crsMetres
	}
	if len(a.BBox) != 4 {
		return invalid("expected four coordinates")
	}
	for _, v := range a.BBox {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return invalid("expected finite coordinates")
		}
	}
	x, y, e, n := a.BBox[0], a.BBox[1], a.BBox[2], a.BBox[3]
	switch a.CRS {
	case crsMetres:
		if x >= 250000 && e <= 540000 && y >= 4430000 && n <= 4810000 && e-x >= 0.1 && n-y >= 0.1 && e-x <= 64000 && n-y <= 64000 {
			return nil
		}
	case crsDegrees:
		if x >= 0 && e <= 3.5 && y >= 40 && n <= 43.5 && e-x >= 1e-6 && n-y >= 1e-6 && e-x <= 0.6 && n-y <= 0.6 {
			return nil
		}
	}
	return invalid("expected an ordered Catalonia bbox up to 64 km per side in EPSG:25831 or 0.6 degrees per side in EPSG:4326")
}

type Period struct {
	Epoch      string `json:"epoch"`
	Layer      string `json:"layer"`
	Start      int    `json:"start_year"`
	End        int    `json:"end_year"`
	Mosaic     bool   `json:"mosaic"`
	Resolution string `json:"resolution,omitempty"`
}

func parseLayer(name string) (Period, bool) {
	m := layers.FindStringSubmatch(name)
	if m == nil {
		return Period{}, false
	}
	start, _ := strconv.Atoi(m[6])
	end := start
	if m[8] != "" {
		end, _ = strconv.Atoi(m[8])
		if end <= start {
			return Period{}, false
		}
	}
	if start < 1945 || end > 2099 {
		return Period{}, false
	}
	return Period{Epoch: m[6] + m[7], Layer: name, Start: start, End: end, Mosaic: end != start, Resolution: m[2]}, true
}
func (p Period) reviewed() bool {
	// ICGC's reuse terms expressly except American flights. Fail closed
	// for earlier material and years beyond the last reviewed release.
	return p.Start >= 1970 && p.End <= 2025
}
func (f *Frame) validate() (Period, error) {
	if err := f.Area.validate(); err != nil {
		return Period{}, err
	}
	if f.Width < 32 || f.Height < 32 || f.Width > 4096 || f.Height > 4096 {
		return Period{}, invalid("width and height must be 32 to 4096 pixels")
	}
	if f.Layer == "" {
		prefix := "ortofoto_color_"
		if f.Epoch < "2000" && f.Epoch != "1993" {
			prefix = "ortofoto_blanc_i_negre_"
		}
		f.Layer = prefix + f.Epoch
	}
	p, ok := parseLayer(f.Layer)
	if !ok || f.Epoch != p.Epoch {
		return Period{}, invalid("expected matching ICGC epoch and visible-spectrum layer")
	}
	if !p.reviewed() {
		return Period{}, fail("rights_unverified", "this layer is outside the reviewed ICGC reuse scope")
	}
	return p, nil
}
func (a Area) mapURL(layer string, w, h int, probe bool) string {
	c := make([]string, 4)
	for i, v := range a.BBox {
		c[i] = strconv.FormatFloat(v, 'f', -1, 64)
	}
	if a.CRS == crsDegrees {
		c[0], c[1], c[2], c[3] = c[1], c[0], c[3], c[2]
	}
	format := "image/jpeg"
	if probe {
		format = "image/png&TRANSPARENT=TRUE"
	}
	return fmt.Sprintf("%sREQUEST=GetMap&VERSION=1.3.0&SERVICE=WMS&CRS=%s&BBOX=%s&WIDTH=%d&HEIGHT=%d&LAYERS=%s&STYLES=&FORMAT=%s", endpoint, a.CRS, strings.Join(c, ","), w, h, layer, format)
}
func (f Frame) url() string { return f.mapURL(f.Layer, f.Width, f.Height, false) }

func refine(_ string, s *jsonschema.Schema) {
	p := s.Properties
	if v := p["crs"]; v != nil {
		v.Enum = []any{crsMetres, crsDegrees}
	}
	if v := p["epoch"]; v != nil {
		v.Pattern = epochRE
	}
	if v := p["layer"]; v != nil {
		v.Pattern = layers.String()
	}
	for key, span := range map[string][2]int{"bbox": {4, 4}, "years": {1, 12}, "capture_ids": {2, maxImages}} {
		if v := p[key]; v != nil {
			min, max := span[0], span[1]
			v.Type, v.Types, v.MinItems, v.MaxItems = "array", nil, &min, &max
			v.UniqueItems = key != "bbox"
			if key == "capture_ids" {
				v.Items.Pattern = snapshot.DigestPattern.String()
			}
		}
	}
	for key, span := range map[string][2]float64{"width": {32, 4096}, "height": {32, 4096}, "offset": {0, 10000}, "limit": {1, maxImages}} {
		if v := p[key]; v != nil {
			min, max := span[0], span[1]
			v.Minimum, v.Maximum = &min, &max
		}
	}
}

type reader func(context.Context, string, int64) ([]byte, error)
type engine struct {
	read reader
	now  func() time.Time
}

func (e engine) day() string { return e.now().UTC().Format(time.DateOnly) }
func Online() []module.Tool {
	var mu sync.Mutex
	var next time.Time
	e := engine{now: time.Now, read: func(ctx context.Context, u string, limit int64) ([]byte, error) {
		if !strings.HasPrefix(u, endpoint) {
			return nil, invalid("unknown ICGC endpoint")
		}
		mu.Lock()
		when := time.Now()
		if next.After(when) {
			when = next
		}
		next = when.Add(time.Second)
		mu.Unlock()
		timer := time.NewTimer(time.Until(when))
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
		}
		b, err := publichttp.ReadPortal(ctx, u, limit)
		var moved *publichttp.PortalLocation
		if errors.As(err, &moved) {
			return nil, fail("fetch_failed", "ICGC redirect refused")
		}
		return b, err
	}}
	return []module.Tool{
		contracts.Contextual("search_orthophotos", "Find ICGC WMS periods and check area coverage with up to six small map probes. Sends public bounds, caches replies. Mosaics do not identify a single flight year.", e.search, refine),
		contracts.Contextual("capture_orthophoto", "Save one ICGC WMS JPEG for explicit public bounds and epoch. Reuses matching local captures. Use dry_run to preview the URL without writing.", e.capture, refine),
	}
}
func Offline() []module.Tool {
	return []module.Tool{contracts.Contextual("compare_orthophotos", "Verify saved ICGC images offline and compare the same frame across epochs. Radiometric differences cannot establish physical change.", compare, refine)}
}
