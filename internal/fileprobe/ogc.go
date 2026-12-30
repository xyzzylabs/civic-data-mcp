package fileprobe

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Service describes advertised operations and layers in document order.
// Formats cover GetMap, tile images or GetRecords output, respectively.
// No URL from the document is used to locate a service.
type Service struct {
	Version    string
	Layers     []Layer
	Formats    []string
	Operations []string
	TileSets   []TileSet
}

// Layer carries the advertised identifiers and inherited WGS84 extent.
// Bounds is west, south, east, north in degrees. All zeros means unknown.
type Layer struct {
	Name   string
	CRS    []string
	Bounds [4]float64
}

const (
	wmsNS  = "http://www.opengis.net/wms"
	wmtsNS = "http://www.opengis.net/wmts/1.0"
	cswNS  = "http://www.opengis.net/cat/csw/2.0.2"
)

var errOGC = errors.New("invalid or unsupported OGC document")

// WMS 1.1.1 can advertise an external DTD. Accept only the inert declaration,
// with no internal subset. encoding/xml does not resolve external references.
var wmsDoctype = regexp.MustCompile(`^DOCTYPE\s+WMT_MS_Capabilities\s+SYSTEM\s+("[^"<>[\]]+"|'[^'<>[\]]+')\s*$`)

type ogcNode struct {
	xml.StartElement
	children []*ogcNode
	text     strings.Builder
}

// Keep one bounded tree because parents may declare their extent after the
// child and WMTS matrix definitions commonly follow all layer references.
func ogcXML(data []byte, wms bool) (*ogcNode, error) {
	if len(data) == 0 || len(data) > 4<<20 {
		return nil, errOGC
	}
	d := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	var root *ogcNode
	var stack []*ogcNode
	nodes := 0
	dtd := false
	layers := 0
	for {
		token, err := d.Token()
		if err == io.EOF && root != nil && len(stack) == 0 {
			return root, nil
		}
		if err != nil {
			return nil, errOGC
		}
		switch v := token.(type) {
		case xml.Directive:
			if !wms || dtd || root != nil || len(v) > 4096 || !wmsDoctype.Match(v) {
				return nil, errOGC
			}
			dtd = true
		case xml.StartElement:
			nodes++
			if len(stack) >= 48 || nodes > 100000 || len(v.Attr) > 64 || len(v.Name.Local) > 256 {
				return nil, errOGC
			}
			switch v.Name.Local {
			case "Layer":
				layers++
				if layers > 4096 {
					return nil, errOGC
				}
			case "Exception":
				// WMS lists its supported error formats under Capability/Exception.
				if !wms || len(stack) != 2 || stack[1].Name.Local != "Capability" {
					return nil, errOGC
				}
			case "ExceptionReport", "ServiceExceptionReport", "ServiceException", "Fault", "Error", "html":
				return nil, errOGC
			}
			for i, attr := range v.Attr {
				for _, other := range v.Attr[:i] {
					if attr.Name == other.Name {
						return nil, errOGC
					}
				}
			}
			n := &ogcNode{StartElement: v}
			if len(stack) == 0 {
				if root != nil || dtd && v.Name.Local != "WMT_MS_Capabilities" {
					return nil, errOGC
				}
				root = n
			} else {
				parent := stack[len(stack)-1]
				parent.children = append(parent.children, n)
			}
			stack = append(stack, n)
		case xml.CharData:
			if len(stack) == 0 {
				if len(bytes.TrimSpace(v)) > 0 {
					return nil, errOGC
				}
			} else {
				stack[len(stack)-1].text.Write(v)
			}
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		}
	}
}

func (n *ogcNode) attr(key string) string {
	for _, a := range n.Attr {
		if a.Name.Space == "" && a.Name.Local == key {
			return strings.TrimSpace(a.Value)
		}
	}
	return ""
}

func (n *ogcNode) all(tag string) []*ogcNode {
	var result []*ogcNode
	for _, c := range n.children {
		if c.Name.Local != tag {
			continue
		}
		switch c.Name.Space {
		case "", wmsNS, wmtsNS, cswNS, "http://www.opengis.net/ows", "http://www.opengis.net/ows/1.1", "http://www.opengis.net/ows/1.0",
			"http://purl.org/dc/elements/1.1/", "http://purl.org/dc/terms/", "http://www.isotc211.org/2005/gmd", "http://www.isotc211.org/2005/gco":
			result = append(result, c)
		}
	}
	return result
}

func (n *ogcNode) one(tag string) *ogcNode {
	a := n.all(tag)
	if len(a) != 1 {
		return nil
	}
	return a[0]
}

func (n *ogcNode) value() string {
	if n == nil || len(n.children) > 0 {
		return ""
	}
	return strings.TrimSpace(n.text.String())
}

func ogcLabel(s string) bool {
	return s != "" && len(s) <= 512 && !strings.Contains(s, "://") && strings.IndexFunc(s, unicode.IsControl) < 0
}

func addLabel(dst *[]string, s string) bool {
	if !ogcLabel(s) {
		return false
	}
	if slices.Contains(*dst, s) {
		return true
	}
	if len(*dst) >= 512 {
		return false
	}
	*dst = append(*dst, s)
	return true
}

// Capabilities parses one complete WMS, WMTS or CSW GetCapabilities response.
// No operation is invoked. A layer list does not prove that tiles are available.
func Capabilities(data []byte, kind string) (Service, error) {
	root, err := ogcXML(data, kind == "wms")
	if err != nil {
		return Service{}, err
	}
	s := Service{Version: root.attr("version"), Layers: []Layer{}, Operations: []string{}, Formats: []string{}, TileSets: []TileSet{}}
	ns, name := root.Name.Space, root.Name.Local
	switch kind {
	case "wms":
		if ns != "" && ns != wmsNS || !(name == "WMS_Capabilities" && s.Version == "1.3.0" || name == "WMT_MS_Capabilities" && s.Version == "1.1.1") {
			return Service{}, errOGC
		}
		cap := root.one("Capability")
		if cap == nil {
			return Service{}, errOGC
		}
		if request := cap.one("Request"); request != nil {
			for _, op := range request.children {
				if op.Name.Space != "" && op.Name.Space != wmsNS && op.Name.Space != "http://www.opengis.net/sld" {
					continue
				}
				if !addLabel(&s.Operations, op.Name.Local) {
					return Service{}, errOGC
				}
				if op.Name.Local == "GetMap" {
					for _, f := range op.all("Format") {
						if !addLabel(&s.Formats, f.value()) {
							return Service{}, errOGC
						}
					}
				}
			}
		}
		for _, l := range cap.all("Layer") {
			if !s.wmsLayer(l, Layer{CRS: []string{}}) {
				return Service{}, errOGC
			}
		}
	case "wmts", "csw":
		if name != "Capabilities" || kind == "wmts" && (ns != wmtsNS || s.Version != "1.0.0") || kind == "csw" && (ns != cswNS || s.Version != "2.0.2") {
			return Service{}, errOGC
		}
		if ops := root.one("OperationsMetadata"); ops != nil {
			for _, op := range ops.all("Operation") {
				name := op.attr("name")
				if !addLabel(&s.Operations, name) {
					return Service{}, errOGC
				}
				if name != "GetRecords" {
					continue
				}
				for _, param := range op.all("Parameter") {
					if !strings.EqualFold(param.attr("name"), "outputFormat") {
						continue
					}
					for _, list := range append(param.all("AllowedValues"), param) {
						for _, f := range list.all("Value") {
							if !addLabel(&s.Formats, f.value()) {
								return Service{}, errOGC
							}
						}
					}
				}
			}
		}
		if kind == "wmts" && !s.wmtsLayers(root.one("Contents")) {
			return Service{}, errOGC
		}
	default:
		return Service{}, errOGC
	}
	if kind == "csw" && len(s.Operations) == 0 || kind != "csw" && len(s.Layers) == 0 {
		return Service{}, errOGC
	}
	return s, nil
}

func (s *Service) wmsLayer(node *ogcNode, parent Layer) bool {
	layer := Layer{CRS: slices.Clone(parent.CRS), Bounds: parent.Bounds}
	for _, system := range append(node.all("CRS"), node.all("SRS")...) {
		if len(system.value()) > 8192 {
			return false
		}
		for _, id := range strings.Fields(system.value()) {
			if !addLabel(&layer.CRS, id) {
				return false
			}
		}
	}
	if !layer.bounds(node) {
		return false
	}
	if len(node.all("Name")) > 0 {
		layer.Name = node.one("Name").value()
		if !ogcLabel(layer.Name) || len(s.Layers) >= 4096 {
			return false
		}
		s.Layers = append(s.Layers, layer)
	}
	for _, nested := range node.all("Layer") {
		if !s.wmsLayer(nested, layer) {
			return false
		}
	}
	return true
}

func (s *Service) wmtsLayers(contents *ogcNode) bool {
	if contents == nil {
		return false
	}
	matrices := map[string]string{}
	choices := map[string][]tileCandidate{}
	for _, matrix := range contents.all("TileMatrixSet") {
		id := matrix.one("Identifier").value()
		crs := matrix.one("SupportedCRS").value()
		if !ogcLabel(id) || !ogcLabel(crs) || matrices[id] != "" {
			return false
		}
		matrices[id] = crs
		choices[id] = probeTiles(matrix, id, crs)
	}
	for _, n := range contents.all("Layer") {
		layer := Layer{Name: n.one("Identifier").value(), CRS: []string{}}
		if !ogcLabel(layer.Name) || len(s.Layers) >= 4096 || !layer.bounds(n) {
			return false
		}
		for _, f := range n.all("Format") {
			if !addLabel(&s.Formats, f.value()) {
				return false
			}
		}
		style := defaultStyle(n)
		best := tileCandidate{score: math.Inf(1)}
		for _, link := range n.all("TileMatrixSetLink") {
			key := link.one("TileMatrixSet").value()
			if !addLabel(&layer.CRS, matrices[key]) {
				return false
			}
			for _, c := range choices[key] {
				if c.score < best.score && c.inLimits(link) {
					best = c
				}
			}
		}
		if best.Matrix != "" && style != "" && coversProbe(layer.Bounds) {
			best.Layer, best.Style = layer.Name, style
			s.TileSets = append(s.TileSets, best.TileSet)
		}
		s.Layers = append(s.Layers, layer)
	}
	return true
}

// BoundingBox is deliberately excluded. Its axis order and units depend on
// the advertised CRS. Only explicitly geographic boxes use lon/lat here.
func (l *Layer) bounds(node *ogcNode) bool {
	var raw []string
	for _, tag := range []string{"EX_GeographicBoundingBox", "LatLonBoundingBox", "WGS84BoundingBox"} {
		for _, b := range node.all(tag) {
			if raw != nil {
				return false
			}
			switch tag {
			case "EX_GeographicBoundingBox":
				for _, field := range []string{"westBoundLongitude", "southBoundLatitude", "eastBoundLongitude", "northBoundLatitude"} {
					raw = append(raw, b.one(field).value())
				}
			case "LatLonBoundingBox":
				raw = []string{b.attr("minx"), b.attr("miny"), b.attr("maxx"), b.attr("maxy")}
			case "WGS84BoundingBox":
				for _, field := range []string{"LowerCorner", "UpperCorner"} {
					v := b.one(field).value()
					if len(v) > 128 {
						return false
					}
					pair := strings.Fields(v)
					if len(pair) != 2 {
						return false
					}
					raw = append(raw, pair...)
				}
			}
		}
	}
	if raw == nil {
		return true
	}
	for i, s := range raw {
		v, e := strconv.ParseFloat(s, 64)
		if e != nil || math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > [2]float64{180, 90}[i%2] {
			return false
		}
		l.Bounds[i] = v
	}
	return l.Bounds[0] < l.Bounds[2] && l.Bounds[1] < l.Bounds[3]
}

// CatalogueRecords counts returned CSW elements only. The advertised total
// may refer to a larger result set or to a hits-only response.
func CatalogueRecords(data []byte) (int, error) {
	root, err := ogcXML(data, false)
	if err != nil || root.Name.Space != cswNS || root.Name.Local != "GetRecordsResponse" {
		return 0, errOGC
	}
	results := root.one("SearchResults")
	if results == nil || results.Name.Space != cswNS || strings.TrimSpace(results.text.String()) != "" {
		return 0, errOGC
	}
	count := 0
	seen := map[string]bool{}
	for _, record := range results.children {
		id := ""
		switch record.Name.Space {
		case cswNS:
			if !slices.Contains([]string{"BriefRecord", "SummaryRecord", "Record"}, record.Name.Local) {
				return 0, errOGC
			}
			for _, identifier := range record.all("identifier") {
				if identifier.Name.Space != "http://purl.org/dc/elements/1.1/" && identifier.Name.Space != "http://purl.org/dc/terms/" {
					continue
				}
				if v := identifier.value(); v != "" {
					id = v
					break
				}
			}
		case "http://www.isotc211.org/2005/gmd":
			if f := record.one("fileIdentifier"); record.Name.Local == "MD_Metadata" && f != nil {
				id = f.one("CharacterString").value()
			}
		}
		if id == "" || seen[id] || len(id) > 1024 || strings.IndexFunc(id, unicode.IsControl) >= 0 || count >= 4096 {
			return 0, errOGC
		}
		seen[id] = true
		count++
	}
	for _, key := range []string{"numberOfRecordsReturned", "numberOfRecordsMatched"} {
		if text := results.attr(key); text != "" {
			n, e := strconv.ParseUint(text, 10, 64)
			if e != nil || n < uint64(count) || (key == "numberOfRecordsReturned" && n != uint64(count)) {
				return 0, errOGC
			}
		}
	}
	return count, nil
}

// TileSet is one candidate tile at the probe point per supported layer. The
// advertised matrix need not be a global web tile grid. No image is fetched.
type TileSet struct {
	Layer, Style, Set, Matrix  string
	Column, Row, Width, Height int
}

type tileCandidate struct {
	TileSet
	score float64
}

// The discovery probe uses one fixed public map location, with a preference
// for an advertised scale near 1:35,000. It is not a coverage assessment.
const probeLon, probeLat = 2.17, 41.39

func coversProbe(b [4]float64) bool {
	return b == [4]float64{} || b[0] <= probeLon && b[1] <= probeLat && probeLon <= b[2] && probeLat <= b[3]
}

func defaultStyle(n *ogcNode) string {
	styles := n.all("Style")
	for _, style := range styles {
		if len(styles) == 1 || style.attr("isDefault") == "true" || style.attr("isDefault") == "1" {
			id := style.one("Identifier").value()
			if ogcLabel(id) {
				return id
			}
		}
	}
	return ""
}

func (n *ogcNode) index(tag string) int {
	v, err := strconv.ParseUint(n.one(tag).value(), 10, 31)
	if err != nil {
		return -1
	}
	return int(v)
}

func (c tileCandidate) inLimits(link *ogcNode) bool {
	limits := link.all("TileMatrixSetLimits")
	if len(limits) == 0 {
		return true
	}
	if len(limits) != 1 {
		return false
	}
	var match *ogcNode
	for _, l := range limits[0].all("TileMatrixLimits") {
		if l.one("TileMatrix").value() != c.Matrix {
			continue
		}
		if match != nil {
			return false
		}
		match = l
	}
	if match == nil {
		return false
	}
	left, top := match.index("MinTileCol"), match.index("MinTileRow")
	return left >= 0 && top >= 0 && left <= c.Column && top <= c.Row && c.Column <= match.index("MaxTileCol") && c.Row <= match.index("MaxTileRow")
}

func probeTiles(set *ogcNode, key, crs string) []tileCandidate {
	switch strings.ToUpper(crs) {
	case "EPSG:3857", "URN:OGC:DEF:CRS:EPSG::3857":
	default:
		return nil
	}
	grids := set.all("TileMatrix")
	if len(grids) > 64 {
		return nil
	}
	const radius = 6378137
	x := radius * probeLon * math.Pi / 180
	y := radius * math.Asinh(math.Tan(probeLat*math.Pi/180))
	seen := map[string]bool{}
	var out []tileCandidate
	for _, g := range grids {
		id := g.one("Identifier").value()
		if !ogcLabel(id) || seen[id] {
			return nil
		}
		seen[id] = true
		corner := g.one("TopLeftCorner").value()
		if len(corner) > 128 {
			continue
		}
		topLeft := strings.Fields(corner)
		scale, err := strconv.ParseFloat(g.one("ScaleDenominator").value(), 64)
		if len(topLeft) != 2 || err != nil || !(scale >= 1000 && scale <= 250000) {
			continue
		}
		left, a := strconv.ParseFloat(topLeft[0], 64)
		top, b := strconv.ParseFloat(topLeft[1], 64)
		width, height := g.index("TileWidth"), g.index("TileHeight")
		if a != nil || b != nil || width < 1 || height < 1 || width > 1024 || height > 1024 {
			continue
		}
		// WMTS scale denominators use a standard 0.28 mm pixel.
		metres := scale * 0.00028
		col := math.Floor((x - left) / (float64(width) * metres))
		row := math.Floor((top - y) / (float64(height) * metres))
		if !(col >= 0 && row >= 0 && col < float64(g.index("MatrixWidth")) && row < float64(g.index("MatrixHeight"))) {
			continue
		}
		tile := TileSet{Set: key, Matrix: id, Column: int(col), Row: int(row), Width: width, Height: height}
		out = append(out, tileCandidate{tile, math.Abs(math.Log(scale / 35000))})
	}
	return out
}
