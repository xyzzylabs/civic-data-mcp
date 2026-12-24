package layers

import (
	"cmp"
	"math"
	"slices"
	"strings"
)

type site struct {
	key      string
	lat, lon float64
	present  []bool // XVPCA buckets with at least one numeric slot at this EOI
}

type SpatialPairs struct {
	Left         int    `json:"left_layer"`
	Right        int    `json:"right_layer"`
	Matches      int    `json:"matches"`
	LeftMatched  int    `json:"left_matched"`
	RightMatched int    `json:"right_matched"`
	Joint        *int   `json:"joint_buckets,omitempty"`
	Examples     []Pair `json:"examples"`
}

type Pair struct {
	Left     string  `json:"left_key"`
	Right    string  `json:"right_key"`
	Distance float64 `json:"distance_m"`
	Joint    *int    `json:"joint_buckets,omitempty"`
}

func pointKind(kind string) bool {
	return kind == "air" || kind == "schools" || kind == "xema-stations"
}

// Each pair is between distinct location layers. XEMA measurements attach
// to their directory point by exact station ID and never form a second site.
func (r *run) pairSites(rows []Row) {
	for i, left := range r.sources {
		if !pointKind(left.kind) {
			continue
		}
		for j := i + 1; j < len(r.sources); j++ {
			right := r.sources[j]
			if !pointKind(right.kind) {
				continue
			}
			paired := r.has("xema") && (left.kind == "air" && right.kind == "xema-stations" || right.kind == "air" && left.kind == "xema-stations")
			group := SpatialPairs{Left: i, Right: j, Examples: []Pair{}}
			union := make([]bool, len(rows))
			if paired {
				group.Joint = new(int)
			}
			matched := map[string]bool{}
			for _, a := range r.data.sites[i] {
				hit := false
				center := Area{Lat: a.lat, Lon: a.lon}
				for _, b := range r.data.sites[j] {
					delta := center.project(xy{b.lon, b.lat})
					distance := math.Hypot(delta.x, delta.y)
					if distance > r.q.PairRadius {
						continue
					}
					hit = true
					matched[b.key] = true
					group.Matches++
					pair := Pair{Left: a.key, Right: b.key, Distance: distance}
					if paired {
						air := a
						if left.kind != "air" {
							air = b
						}
						station := r.refs["xema"]
						pair.Joint = new(int)
						for n, present := range air.present {
							if present && rows[n].Cells[station].Records > 0 {
								rows[n].PairedAirIDs = append(rows[n].PairedAirIDs, air.key)
								(*pair.Joint)++
								if !union[n] {
									union[n] = true
									(*group.Joint)++
								}
							}
						}
					}
					group.Examples = append(group.Examples, pair)
				}
				if hit {
					group.LeftMatched++
				}
			}
			group.RightMatched = len(matched)
			slices.SortFunc(group.Examples, func(a, b Pair) int {
				return cmp.Or(cmp.Compare(a.Distance, b.Distance), strings.Compare(a.Left, b.Left), strings.Compare(a.Right, b.Right))
			})
			group.Examples = group.Examples[:min(len(group.Examples), 20)]
			r.out.Pairs = append(r.out.Pairs, group)
		}
	}
}
