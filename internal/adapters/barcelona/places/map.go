package places

import (
	"encoding/json"

	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/equipment"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/layers"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

type page struct {
	Collection
	area               layers.Area
	limit, skip, bytes int
	err                error
}

// Counts cover the full layer, even when the response holds just one page.
// The matched offset is stable for immutable source rows and sorted native IDs.
func (p *page) add(g Geometry, props Properties) {
	p.Matched++
	if p.Matched <= p.skip || len(p.Features) == p.limit || p.err != nil {
		return
	}
	props.SnapshotID = p.SnapshotID
	f := Feature{Type: "Feature", ID: p.SnapshotID + "/" + strconv.Itoa(p.Total), Geometry: g, Properties: props}
	raw, err := json.Marshal(f)
	if err != nil || len(raw) > 512<<10 {
		p.err = fail("budget_exceeded", "one feature exceeds the map page budget")
		return
	}
	if p.bytes+len(raw) > 512<<10 {
		p.limit = len(p.Features)
		return
	}
	p.bytes += len(raw)
	p.Features = append(p.Features, f)
}

func (p *page) point(y, x float64, props Properties) {
	p.Total++
	if !validPoint(y, x) {
		p.Unlocated++
		return
	}
	if p.area.Contains(y, x) {
		p.add(Geometry{"Point", [2]float64{x, y}}, props)
	}
}

var instant = regexp.MustCompile("^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$")

func (p *page) timeline(m snapshot.Manifest, b []byte) error {
	at, err := time.Parse(time.RFC3339, p.At)
	if err != nil || !instant.MatchString(p.At) {
		return invalid("supply at as a second-resolution RFC3339 instant with offset")
	}
	start, end, err := snapshot.Month(m.DeclaredMonth, m.Timezone)
	if err != nil {
		return err
	}
	if at.Before(start) || !at.Before(end) {
		return invalid("at falls outside the location snapshot month")
	}
	if m.Transform == bicing.LocationVersion {
		p.Kind = "positions"
		index, err := bicing.DecodeLocations(m, b)
		if err != nil {
			return err
		}
		for _, id := range slices.Sorted(maps.Keys(index.Stations)) {
			point, tick, ok := index.At(id, at.Unix())
			if !ok {
				p.Total++
				p.Unlocated++
				continue
			}
			p.point(point.Lat, point.Lon, Properties{Key: id, ObservedAt: time.Unix(tick, 0).UTC().Format(time.RFC3339)})
		}
	} else {
		p.Kind = "equipment"
		index, err := equipment.Decode(m, b)
		if err != nil {
			return err
		}
		for _, id := range slices.Sorted(maps.Keys(index.Installations)) {
			point, ok := index.At(id, at)
			if !ok {
				p.Total++
				p.Unlocated++
				continue
			}
			p.point(point.Lat, point.Lon, Properties{Key: id, Boundary: point.Boundary})
		}
	}
	return nil
}

func (p *page) table(m snapshot.Manifest, b, raw []byte) error {
	if m.Profile != nil {
		p.Kind = "profile"
		p.Edition = m.Profile.Edition
		return profilePoints(m, b, raw, func(id, name string, y, x float64) {
			p.point(y, x, Properties{Key: id, Name: name})
		})
	}
	index, err := tabular.Decode(m, b)
	if err != nil {
		return err
	}
	p.Kind = index.Kind
	_, err = tabular.Visit(m, b, raw, func(row []string) error {
		props := Properties{Key: strings.TrimSpace(row[0]), Name: row[1]}
		var lat, lon string
		switch p.Kind {
		case "districts":
			p.Total++
			if p.area.District != "" {
				if props.Key != p.area.District {
					return nil
				}
			} else {
				hit, err := p.area.Intersects(row[4])
				if err != nil {
					return fail("schema_changed", "invalid district polygon")
				}
				if !hit {
					return nil
				}
			}
			var g Geometry
			if json.Unmarshal([]byte(row[4]), &g) != nil {
				return fail("schema_changed", "invalid district geometry")
			}
			p.add(g, props)
			return nil
		case "road-map":
			p.Total++
			hit, err := p.area.Road(row[2])
			if err != nil {
				p.Unlocated++
				return nil
			}
			if hit {
				fields := strings.Split(row[2], ",")
				line := make([][2]float64, len(fields)/2)
				for i, f := range fields {
					line[i/2][i%2], _ = strconv.ParseFloat(strings.TrimSpace(f), 64)
				} // validated by Area.Road
				p.add(Geometry{"LineString", line}, props)
			}
			return nil
		case "gauge-sites":
			lat, lon = row[10], row[9]
		case "stations":
			lat, lon = row[2], row[3]
		case "agenda":
			lat, lon = row[6], row[7]
		case "culture":
			lat, lon, props.Name = row[3], row[4], ""
		case "auditoriums":
			lat, lon, props.Name, props.Key = row[14], row[15], row[2], ""
		}
		y, x := parsePoint(lat, lon)
		p.point(y, x, props)
		return nil
	})
	return err
}

func (p *page) district(root string) error {
	m, b, raw, err := snapshot.LoadSource(root, p.DistrictSnapshotID)
	if err != nil {
		return err
	}
	if m.Input.Synthetic != p.Synthetic {
		return invalid("cannot mix synthetic and publisher locations")
	}
	index, err := tabular.Decode(m, b)
	if err != nil {
		return err
	}
	if index.Kind != "districts" {
		return invalid("district_snapshot_id must identify district boundaries")
	}
	n := 0
	_, err = tabular.Visit(m, b, raw, func(row []string) error {
		if row[0] == p.area.District {
			n++
			if p.area.SetDistrict(row[4]) != nil {
				return fail("schema_changed", "invalid district boundary")
			}
		}
		return nil
	})
	if err == nil && n != 1 {
		return invalid("district must match exactly one polygon")
	}
	return err
}

func (q MapRequest) cursor(skip int) string {
	q.Cursor = ""
	b, _ := json.Marshal(q)
	n := strconv.Itoa(skip)
	return n + "." + snapshot.Hash(append(b, n...))
}

// GeoJSON returns full selected geometries, including line and polygon
// crossings. It never clips features, assigns observed values or fetches URLs.
func GeoJSON(root string, q MapRequest) (Collection, error) {
	var empty Collection
	if q.Limit == 0 {
		q.Limit = 20
	}
	p := page{Collection: Collection{
		Type: "FeatureCollection", Features: []Feature{}, SnapshotID: q.SnapshotID, DistrictSnapshotID: q.DistrictSnapshotID, At: q.At,
	}, limit: q.Limit, area: layers.Area{Lat: q.Lat, Lon: q.Lon, Radius: q.Radius, District: q.District}}
	if p.limit < 1 || p.limit > 100 || !snapshot.DigestPattern.MatchString(q.SnapshotID) {
		return empty, invalid("supply snapshot_id and a limit of 1 to 100")
	}
	if q.Lat != 0 || q.Lon != 0 || q.Radius != 0 {
		if q.District != "" || !(q.Radius >= 1 && q.Radius <= 10000 && validPoint(q.Lat, q.Lon)) {
			return empty, invalid("supply a WGS84 circle of 1 to 10000 metres or a district")
		}
	}
	if q.District == "" && q.DistrictSnapshotID != "" || q.District != "" && !districtCode(q.District) {
		return empty, invalid("supply a two-digit Barcelona district code")
	}
	if q.Cursor != "" {
		n, _, _ := strings.Cut(q.Cursor, ".")
		skip, err := strconv.Atoi(n)
		if err != nil || skip <= 0 || q.Cursor != q.cursor(skip) {
			return empty, invalid("cursor must match this map query")
		}
		p.skip = skip
	}
	m, b, raw, err := snapshot.LoadSource(root, q.SnapshotID)
	if err != nil {
		return empty, err
	}
	if !SupportsGeoJSON(m) {
		return empty, fail("unsupported_edition", "select a snapshot with its own location geometry")
	}
	if m.Profile == nil && q.Radius != 0 && !(q.Lat >= 41.3 && q.Lat <= 41.48 && q.Lon >= 2.05 && q.Lon <= 2.25) {
		return empty, invalid("supply a Barcelona circle centre in lat and lon")
	}
	p.City = cityOf(m)
	if p.City == "" {
		return empty, fail("schema_changed", "invalid city on map profile")
	}
	p.Synthetic = m.Input.Synthetic
	if q.District != "" {
		if p.City != "barcelona" {
			return empty, invalid("Barcelona districts cannot filter another city's map")
		}
		if m.Transform == tabular.Version && m.Parser == "native-districts/v1" {
			if p.DistrictSnapshotID != "" && p.DistrictSnapshotID != q.SnapshotID {
				return empty, invalid("select one district boundary edition")
			}
			p.DistrictSnapshotID = q.SnapshotID
		} else if p.DistrictSnapshotID == "" {
			return empty, invalid("district filtering requires district_snapshot_id")
		}
		if err = p.district(root); err != nil {
			return empty, err
		}
	}
	if m.Transform == bicing.LocationVersion || m.Transform == equipment.Version {
		err = p.timeline(m, b)
	} else if q.At != "" {
		return empty, invalid("only time-indexed location snapshots accept at")
	} else if m.Transform == Version {
		p.Kind = editions[m.Input.File].kind
		err = replay(m, b, raw, func(r record) {
			if r.lat == 0 {
				p.Total++
				p.Unlocated++
				return
			}
			p.point(r.lat, r.lon, Properties{Key: r.id, Name: r.label()})
		})
	} else {
		err = p.table(m, b, raw)
	}
	if err != nil {
		return empty, err
	}
	if p.err != nil {
		return empty, p.err
	}
	if p.skip > 0 && p.skip >= p.Matched {
		return empty, invalid("cursor outside result set")
	}
	if next := p.skip + len(p.Features); next < p.Matched {
		p.Next = q.cursor(next)
	}
	return p.Collection, nil
}

// SupportsGeoJSON reports whether the snapshot itself has a geometry source.
// A street name register needs separate address points for geocoding.
func SupportsGeoJSON(m snapshot.Manifest) bool {
	switch m.Transform {
	case bicing.LocationVersion, equipment.Version:
		return true
	case Version:
		return m.DatasetID == AddressesID || m.DatasetID == LandmarksID
	case tabular.Version:
		if m.Profile != nil {
			return m.Profile.Latitude != "" && m.Profile.Longitude != ""
		}
		switch m.Parser {
		case "native-stations/v1", "native-auditoriums/v1", "native-agenda/v1", "native-culture/v1", "native-gauge-sites/v1", "native-road-map/v1", "native-districts/v1":
			return true
		}
	}
	return false
}
