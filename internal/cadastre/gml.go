package cadastre

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Streaming Latin-1 conversion keeps a city archive out of RAM.
type latin struct {
	src  io.Reader
	buf  [16384]byte
	data bytes.Buffer
}

func (r *latin) Read(p []byte) (int, error) {
	if r.data.Len() == 0 {
		n, err := r.src.Read(r.buf[:])
		if n == 0 {
			return 0, err
		}
		run := 0
		for i, b := range r.buf[:n] {
			if b >= 128 {
				r.data.Write(r.buf[run:i])
				r.data.WriteRune(rune(b))
				run = i + 1
			}
		}
		r.data.Write(r.buf[run:n])
	}
	return r.data.Read(p)
}
func decoder(r io.Reader) *xml.Decoder {
	d := xml.NewDecoder(r)
	d.CharsetReader = func(name string, in io.Reader) (io.Reader, error) {
		if strings.EqualFold(name, "ISO-8859-1") {
			return &latin{src: in}, nil
		}
		return nil, errors.New("unsupported charset")
	}
	return d
}

type gmlFeature struct {
	ID       string `xml:"id,attr"`
	Start    string `xml:"dateOfConstruction>DateOfEvent>beginning"`
	End      string `xml:"dateOfConstruction>DateOfEvent>end"`
	Floors   string `xml:"numberOfFloorsAboveGround"`
	Surfaces []struct {
		CRS     string `xml:"srsName,attr"`
		Patches []struct {
			Exteriors []posList `xml:"exterior>LinearRing>posList"`
			Holes     []posList `xml:"interior>LinearRing>posList"`
		} `xml:"patches>PolygonPatch"`
	} `xml:"geometry>BuildingGeometry>geometry>Surface"`
}
type posList struct {
	Count int    `xml:"count,attr"`
	Dim   int    `xml:"srsDimension,attr"`
	Text  string `xml:",chardata"`
}
type Period struct {
	Begin  string `json:"begin,omitempty"`
	End    string `json:"end,omitempty"`
	Status string `json:"status"`
}

func period(start, end string) Period {
	p := Period{Begin: start, End: end, Status: "unknown"}
	if start == "" && end == "" {
		return p
	}
	p.Status = "invalid_or_incomplete"
	a, err := time.Parse("2006-01-02T15:04:05", start)
	b, err2 := time.Parse("2006-01-02T15:04:05", end)
	if err != nil || err2 != nil || a.Year() == 0 || b.Before(a) {
		return p
	}
	p.Status = "interval"
	if a.Equal(b) {
		p.Status = "single"
	}
	return p
}

type point [2]float64
type Patch struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"`
	Number     int       `json:"patch"`
	Parent     string    `json:"parent_id,omitempty"`
	ParentDate *Period   `json:"parent_construction,omitempty"`
	Date       Period    `json:"construction"`
	Floors     *int      `json:"floors_above_ground"`
	Rings      [][]point `json:"rings"`
}

func ring(p posList) ([]point, error) {
	fields := strings.Fields(p.Text)
	if len(fields) < 8 || len(fields)%2 != 0 || len(fields) > 100000 || (p.Count != 0 && p.Count != len(fields)/2) || (p.Dim != 0 && p.Dim != 2) {
		return nil, bad
	}
	pts := make([]point, len(fields)/2)
	for i, s := range fields {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(v) || math.Abs(v) > 1e7 {
			return nil, bad
		}
		pts[i/2][i%2] = v
	}
	if pts[0] != pts[len(pts)-1] {
		return nil, bad
	}
	return pts, nil
}

const (
	gmlSpace      = "http://www.opengis.net/gml/3.2"
	buildingSpace = "http://inspire.jrc.ec.europa.eu/schemas/bu-ext2d/2.0"
)

var objectID = regexp.MustCompile("^ES[.]SDGC[.]BU[.][A-Z0-9]{1,32}(_part[0-9]+)?$")
var crsPattern = regexp.MustCompile("^urn:ogc:def:crs:EPSG::(25829|25830|25831|4083)$")

type assembler struct {
	info    *Receipt
	parents map[string]Period
	seen    map[string]bool
	out     io.Writer
	size    int
}

func (a *assembler) add(b gmlFeature, kind string) error {
	if !objectID.MatchString(b.ID) || a.seen[b.ID] || len(a.seen) >= 1000000 || len(b.Surfaces) != 1 || len(b.Start) > 64 || len(b.End) > 64 {
		return bad
	}
	a.seen[b.ID] = true
	s := b.Surfaces[0]
	if !crsPattern.MatchString(s.CRS) || len(s.Patches) == 0 {
		return bad
	}
	crs := "EPSG:" + strings.TrimPrefix(s.CRS, "urn:ogc:def:crs:EPSG::")
	r := a.info
	if r.CRS != "" && r.CRS != crs {
		return bad
	}
	r.CRS = crs
	p := Patch{ID: b.ID, Kind: kind, Date: period(b.Start, b.End)}
	if b.Floors != "" {
		n, err := strconv.Atoi(b.Floors)
		if err != nil || n < 0 || n > 1000 {
			return bad
		}
		p.Floors = &n
	}
	parent, _, part := strings.Cut(b.ID, "_part")
	if part != (kind == "BuildingPart") {
		return bad
	}
	if part {
		r.Parts++
		if p.Floors == nil {
			r.UnknownFloors++
		} else if *p.Floors == 0 {
			r.ZeroFloors++
		}
		p.Parent = parent
		if value, ok := a.parents[parent]; ok {
			p.ParentDate = &value
		} else {
			r.Unmatched++
		}
	} else {
		a.parents[b.ID] = p.Date
		r.Buildings++
		switch p.Date.Status {
		case "single":
			r.YearCounts[b.Start[:4]]++
		case "interval":
			r.Intervals++
		default:
			r.UnknownDates++
		}
	}
	for i, g := range s.Patches {
		if len(g.Exteriors) != 1 {
			return bad
		}
		p.Number = i + 1
		p.Rings = nil
		for _, positions := range append(g.Exteriors, g.Holes...) {
			pts, err := ring(positions)
			if err != nil {
				return err
			}
			p.Rings = append(p.Rings, pts)
		}
		r.Patches++
		r.Holes += len(g.Holes)
		line, err := json.Marshal(p)
		if err != nil || len(line) > maxPatch || a.size+len(line)+1 > maxIndex {
			return budget
		}
		a.size += len(line) + 1
		if _, err = a.out.Write(append(line, '\n')); err != nil {
			return storage
		}
	}
	return nil
}

func (a *assembler) parse(ctx context.Context, z *zip.File, kind string) error {
	f, err := z.Open()
	if err != nil {
		return bad
	}
	defer f.Close()
	bounded := &io.LimitedReader{R: f, N: int64(z.UncompressedSize64) + 1}
	limit := &io.LimitedReader{R: bounded, N: 4 << 20}
	d := decoder(limit)
	depth, count := 0, 0
	done, hasMember := false, false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		limit.N = 4 << 20
		tok, err := d.Token()
		if err == io.EOF && done && bounded.N == 1 && count > 0 {
			return nil
		}
		if err != nil {
			return bad
		}
		switch v := tok.(type) {
		case xml.StartElement:
			if done {
				return bad
			}
			switch depth {
			case 0:
				if v.Name.Space != gmlSpace || v.Name.Local != "FeatureCollection" {
					return bad
				}
				depth++
			case 1:
				hasMember = false
				if v.Name.Space != gmlSpace || v.Name.Local != "featureMember" {
					return bad
				}
				depth++
			case 2:
				if hasMember || v.Name.Space != buildingSpace || v.Name.Local != kind {
					return bad
				}
				hasMember = true
				var b gmlFeature
				if err := d.DecodeElement(&b, &v); err != nil {
					return bad
				}
				if err := a.add(b, kind); err != nil {
					return err
				}
				count++
			default:
				return bad
			}
		case xml.EndElement:
			if depth == 2 && !hasMember {
				return bad
			}
			depth--
			if depth == 0 {
				done = true
			}
		case xml.Directive:
			return bad
		case xml.CharData:
			if len(bytes.TrimSpace(v)) != 0 {
				return bad
			}
		}
	}
}

func index(ctx context.Context, raw []byte, r *Receipt, w io.Writer) error {
	zipFile, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(zipFile.File) > 8 {
		return bad
	}
	prefix := "A.ES.SDGC.BU."
	code := r.Municipality[:5]
	md := prefix + "MD." + code + ".xml"
	entries := map[string]*zip.File{}
	var size uint64
	for _, z := range zipFile.File {
		if z.UncompressedSize64 > 1<<30 || entries[z.Name] != nil || !z.Mode().IsRegular() {
			return bad
		}
		size += z.UncompressedSize64
		if size > 1536<<20 {
			return budget
		}
		switch z.Name {
		case md, prefix + code + ".building.gml", prefix + code + ".buildingpart.gml", prefix + code + ".otherconstruction.gml":
			entries[z.Name] = z
		default:
			return bad
		}
	}
	if entries[md] == nil || entries[md].UncompressedSize64 > 1<<20 {
		return bad
	}
	f, err := entries[md].Open()
	if err != nil {
		return bad
	}
	meta, e := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	f.Close()
	var doc struct {
		Date  string `xml:"dateStamp>Date"`
		Title string `xml:"identificationInfo>MD_DataIdentification>citation>CI_Citation>title>CharacterString"`
	}
	if e != nil || decoder(bytes.NewReader(meta)).Decode(&doc) != nil || !strings.HasPrefix(doc.Title, "Buildings of "+r.Municipality+" (") {
		return bad
	}
	if _, err := time.Parse(time.DateOnly, doc.Date); err != nil {
		return bad
	}
	r.Edition = doc.Date
	r.YearCounts = map[string]int{}
	out := bufio.NewWriterSize(w, 128<<10)
	a := assembler{info: r, out: out, parents: map[string]Period{}, seen: map[string]bool{}}
	for _, kind := range []string{"Building", "BuildingPart"} {
		entry := entries[prefix+code+"."+strings.ToLower(kind)+".gml"]
		if entry == nil {
			return bad
		}
		if err := a.parse(ctx, entry, kind); err != nil {
			if err == bad {
				return fail("invalid_format", fmt.Sprintf("unsupported %s member or geometry after %d features", kind, len(a.seen)))
			}
			return err
		}
	}
	if out.Flush() != nil {
		return storage
	}
	return nil
}
