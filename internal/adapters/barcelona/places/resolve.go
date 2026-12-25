package places

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

// Aliases only match a corresponding name in a verified local inventory.
// They never contain a coordinate or a publisher identifier.
var aliases = map[string]string{
	"саграда фамилия": "sagrada familia", "собор святого семейства": "sagrada familia",
	"temple expiatori de la sagrada familia basilica": "sagrada familia",
	"basilica de la sagrada familia":                  "sagrada familia", "sagrada familia basilica": "sagrada familia",
	"площадь каталонии": "placa catalunya", "catalonia square": "placa catalunya", "catalunya square": "placa catalunya",
	"парк гуэль": "park guell", "parc guell": "park guell", "parque guell": "park guell",
	"дом бальо": "casa batllo", "эйшампле": "eixample", "грасиа": "gracia", "пасео де грасиа": "passeig gracia",
	"old city": "ciutat vella", "ciudad vieja": "ciutat vella",
}

var prefixes = map[string]string{
	"pl": "placa", "plaza": "placa", "placa": "placa",
	"pg": "passeig", "paseo": "passeig", "passeig": "passeig",
	"av": "avinguda", "avda": "avinguda", "avenida": "avinguda", "avinguda": "avinguda",
	"c": "carrer", "calle": "carrer", "carrer": "carrer",
	"rbla": "rambla", "rambla": "rambla", "ptge": "passatge", "pasaje": "passatge", "passatge": "passatge",
	"trav": "travessera", "travesera": "travessera", "travessera": "travessera",
}

func canonical(s string) string {
	s = catalog.Normalize(s)
	s = strings.TrimPrefix(s, "la ")
	if a := aliases[s]; a != "" {
		return a
	}
	w, tail, ok := strings.Cut(s, " ")
	if !ok || prefixes[w] == "" {
		return s
	}
	for _, article := range []string{"de ", "del ", "d "} {
		if strings.HasPrefix(tail, article) {
			tail = strings.TrimPrefix(tail, article)
			break
		}
	}
	if tail == "cataluna" {
		tail = "catalunya"
	}
	return prefixes[w] + " " + tail
}

var houseNumber = regexp.MustCompile("^(.+) ([0-9]{1,5})(?: ?([a-z]))?$")
var leadingNumber = regexp.MustCompile("^([0-9]{1,5}[a-z]?) ([^0-9].*)$")

type search struct {
	key, number        string
	district           bool
	limit, best, count int
	candidates         []Candidate
}

func (s *search) parse(input string) {
	q := strings.TrimSuffix(catalog.Normalize(input), " barcelona")
	for _, prefix := range []string{"district ", "districte ", "distrito ", "район "} {
		if strings.HasPrefix(q, prefix) {
			q = strings.TrimPrefix(q, prefix)
			q = strings.TrimPrefix(q, "de ")
			s.district = true
			break
		}
	}
	if !s.district {
		if parts := leadingNumber.FindStringSubmatch(q); parts != nil {
			q = parts[2] + " " + parts[1]
		}
		if parts := houseNumber.FindStringSubmatch(q); parts != nil {
			q = parts[1]
			s.number = number(parts[2], parts[3])
			if s.number == "" {
				s.number = "0"
			}
		}
	}
	s.key = canonical(q)
}

func (s *search) rank(name string) int {
	return s.rankKey(canonical(name))
}

func (s *search) rankKey(key string) int {
	if key == s.key {
		return 3
	}
	if s.number == "" && len(s.key) >= 3 && strings.Contains(" "+key, " "+s.key) {
		return 1
	}
	return 0
}

func compare(a, b Candidate) int {
	return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID), cmp.Compare(a.SnapshotID, b.SnapshotID))
}

func (s *search) add(c Candidate, rank int) {
	if rank < 1 || rank < s.best || (s.district && c.Kind != "district") || (s.number != "" && c.Kind != "address" && c.Kind != "profile") {
		return
	}
	if rank > s.best {
		s.candidates = nil
		s.count = 0
		s.best = rank
	}
	c.Match = "normalized"
	if rank == 1 {
		c.Match = "partial"
	}
	c.Validity = "Reference snapshot only. Historical applicability unverified."
	s.count++
	i, _ := slices.BinarySearchFunc(s.candidates, c, compare)
	if i < s.limit {
		s.candidates = slices.Insert(s.candidates, i, c)
		if len(s.candidates) > s.limit {
			s.candidates = s.candidates[:s.limit]
		}
	}
}

func cityOf(m snapshot.Manifest) string {
	if m.Profile == nil {
		return "barcelona"
	}
	return catalog.CityKey(m.Profile.City)
}

type references struct {
	city      string
	snapshots []snapshot.Snapshot
	native    map[string]snapshot.Snapshot
	editions  map[string]int
}

var year = regexp.MustCompile("^[0-9]{4}$")

func referenceSet(root string, q Request) (references, error) {
	var empty references
	city := catalog.CitySlug(q.City)
	if q.City != "" && city == "" {
		return empty, invalid("expected a city slug")
	}
	if q.Year != "" && !year.MatchString(q.Year) {
		return empty, invalid("expected a profile edition year YYYY")
	}
	ids := q.SnapshotIDs
	if len(ids) > 8 {
		return empty, invalid("select up to 8 reference snapshots")
	}
	// Existing unscoped lookups must not change when a new pack is installed.
	nativeOnly := city == "" && len(ids) == 0
	if nativeOnly {
		city = "barcelona"
	}
	entries, err := snapshot.List(root)
	if err != nil {
		return empty, err
	}
	refs := references{city: city, native: map[string]snapshot.Snapshot{}, editions: map[string]int{}}
	for _, entry := range entries {
		m := entry.Source
		if len(ids) > 0 && !slices.Contains(ids, entry.ID) {
			continue
		}
		if q.Year != "" && (m.Profile == nil || m.Profile.Edition != q.Year) {
			continue
		}
		if m.Profile != nil {
			if nativeOnly || !SupportsGeoJSON(m) || m.Profile.Label == "" || !strings.HasPrefix(m.DatasetID, "pack:"+m.Profile.City+":") {
				continue
			}
		} else if m.Transform != Version && !(m.DatasetID == catalog.DistrictsID && m.Transform == tabular.Version) {
			continue
		}
		refCity := cityOf(m)
		if refCity == "" || refs.city != "" && refs.city != refCity {
			if len(ids) > 0 {
				return empty, invalid("select place references from the same requested city")
			}
			continue
		}
		refs.city = refCity
		refs.editions[m.DatasetID]++
		if refs.editions[m.DatasetID] > 1 && (m.Profile == nil || len(ids) > 0) {
			return empty, fail("ambiguous_edition", "select one snapshot per place reference using snapshot_ids")
		}
		if len(refs.snapshots) > 0 && refs.snapshots[0].Source.Input.Synthetic != m.Input.Synthetic {
			return empty, invalid("select only synthetic or only publisher references")
		}
		if len(refs.snapshots) >= 8 {
			return empty, fail("budget_exceeded", "narrow the search with up to 8 snapshot_ids")
		}
		if m.Profile == nil {
			refs.native[m.DatasetID] = entry
		}
		refs.snapshots = append(refs.snapshots, entry)
	}
	if len(ids) > 0 && len(ids) != len(refs.snapshots) {
		return empty, invalid("unknown, duplicate or unsupported place reference for the requested edition")
	}
	return refs, nil
}

type street struct {
	name        string
	rank, count int
	lat, lon    float64
}

// Resolve requires exact normalized matches for a unique answer. A single
// substring match or a truncated list of ties never becomes a resolved point.
func Resolve(root string, q Request) (Result, error) {
	var result Result
	if q.Limit == 0 {
		q.Limit = 5
	}
	if len(q.Query) > 256 || q.Limit < 1 || q.Limit > 20 {
		return result, invalid("expected up to 256 query bytes and a limit of 1 to 20")
	}
	key := catalog.Normalize(q.Query)
	if key == "" {
		return result, invalid("supply a place name")
	}
	refs, err := referenceSet(root, q)
	if err != nil {
		return result, err
	}
	// A numeric suffix in another city's point inventory may be part
	// of a station name. Never treat it as a Barcelona building number.
	city := refs.city
	s := search{limit: q.Limit, key: key}
	if city == "barcelona" {
		s.parse(q.Query)
		if s.key == "" {
			return result, invalid("supply a place name")
		}
	}
	result.City, result.Year = city, q.Year
	result.Query = q.Query
	result.SnapshotIDs = []string{}
	result.Candidates = []Candidate{}
	for _, ref := range refs.snapshots {
		result.SnapshotIDs = append(result.SnapshotIDs, ref.ID)
		result.Synthetic = ref.Source.Input.Synthetic
	}
	slices.Sort(result.SnapshotIDs)
	if city == "barcelona" && q.Year == "" {
		for _, id := range []string{StreetsID, AddressesID, LandmarksID, catalog.DistrictsID} {
			if _, ok := refs.native[id]; !ok {
				result.Missing = append(result.Missing, id)
			}
		}
	}
	// Process the name register before the address points used to locate it.
	streets := map[string]*street{}
	if ref, ok := refs.native[StreetsID]; ok {
		m, b, raw, err := snapshot.LoadSource(root, ref.ID)
		if err != nil {
			return Result{}, err
		}
		if err = replay(m, b, raw, func(r record) {
			rank := s.rank(r.name)
			if s.number != "" && rank == 0 {
				// A bare street name can refer to several roads. Preserve all ties.
				prefix, tail, _ := strings.Cut(canonical(r.name), " ")
				if prefixes[prefix] != "" && tail == s.key {
					rank = 2
				}
			}
			if rank > 0 {
				streets[r.id] = &street{name: r.name, rank: rank}
			}
		}); err != nil {
			return Result{}, err
		}
	}
	// Dated tables with unrelated names must not block other directories.
	// Even a single matching row may refer to a superseded table, so test
	// conflicting editions before trimming the candidate list.
	conflictRank := 0
	for _, ref := range refs.snapshots {
		if ref.Source.DatasetID == StreetsID {
			continue
		}
		m, b, raw, err := snapshot.LoadSource(root, ref.ID)
		if err != nil {
			return Result{}, err
		}
		base := Candidate{SnapshotID: ref.ID, AccessDate: m.AccessDate}
		switch m.DatasetID {
		case AddressesID:
			base.StreetSnapshotID = refs.native[StreetsID].ID
			err = replay(m, b, raw, func(r record) {
				st := streets[r.id]
				if st == nil || r.lat == 0 {
					return
				}
				if s.number == "" {
					st.lat += r.lat
					st.lon += r.lon
					st.count++
				} else if strings.EqualFold(r.start, s.number) || strings.EqualFold(r.end, s.number) {
					c := base
					r.name = st.name
					c.ID, c.Kind, c.Name, c.District = fmt.Sprintf("%s/%d", r.id, r.row), "address", r.label(), r.district
					c.Lat, c.Lon, c.Accuracy = r.lat, r.lon, "building_address_point"
					s.add(c, st.rank)
				}
			})
			for code, st := range streets {
				if st.count == 0 {
					continue
				}
				c := base
				c.ID, c.Kind, c.Name = code, "street", st.name
				c.Lat, c.Lon, c.Accuracy = st.lat/float64(st.count), st.lon/float64(st.count), "mean_of_address_points_approximate"
				// A named destination is more specific than an address mean for
				// the same name (for instance La Plaça de Catalunya).
				s.add(c, min(st.rank, 2))
			}
		case LandmarksID:
			err = replay(m, b, raw, func(r record) {
				if r.lat == 0 {
					return
				}
				c := base
				c.ID, c.Kind, c.Name, c.District = r.id, "landmark", r.name, r.district
				c.Lat, c.Lon, c.Accuracy = r.lat, r.lon, "directory_point"
				s.add(c, s.rank(r.name))
			})
		case catalog.DistrictsID:
			_, err = tabular.Visit(m, b, raw, func(row []string) error {
				c := base
				c.ID, c.District, c.Name, c.Kind, c.Accuracy = row[0], row[0], row[1], "district", "district_polygon"
				rank := s.rank(c.Name)
				if s.key == c.ID {
					rank = 3
				}
				s.add(c, rank)
				return nil
			})
		default:
			err = profilePoints(m, b, raw, func(id, name string, lat, lon float64) {
				if !validPoint(lat, lon) || s.district {
					return
				}
				c := base
				c.ID, c.Name, c.Kind, c.Accuracy = id, name, "profile", "profile_point"
				c.Lat, c.Lon, c.Edition = lat, lon, m.Profile.Edition
				rank := s.rankKey(catalog.Normalize(name))
				// A declared single-column key can locate a site without guessing a
				// spelling. Row ordinals and partial identifiers are never aliases.
				if city != "barcelona" && len(m.Profile.KeyColumns) == 1 && strings.EqualFold(strings.TrimSpace(q.Query), id) {
					rank = 3
				}
				if city == "barcelona" {
					rank = s.rank(name)
					if s.number != "" {
						if canonical(name) != s.key+" "+s.number {
							return
						}
						rank = 3
					}
				}
				if refs.editions[m.DatasetID] > 1 {
					conflictRank = max(conflictRank, rank)
				}
				s.add(c, rank)
			})
		}
		if err != nil {
			return Result{}, err
		}
	}
	if conflictRank > 0 && conflictRank == s.best {
		return Result{}, fail("ambiguous_edition", "multiple installed versions of a matching point table. Select an edition with year or snapshot_ids")
	}
	result.Total = s.count
	result.Candidates = append(result.Candidates, s.candidates...)
	result.Status = "ambiguous"
	if s.count == 0 {
		result.Status = "not_found"
	} else if s.count == 1 && s.best > 1 {
		result.Status = "resolved"
	}
	return result, nil
}
