package portalcatalog

import (
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
)

// Suggestion describes compatible fields in the two samples. Join is only
// populated when both inputs are addressable and every parameter is known.
type Suggestion struct {
	Modes            []string            `json:"modes"`
	Mode             string              `json:"mode"`
	Grain            string              `json:"grain,omitempty"`
	SpatialPredicate string              `json:"spatial_predicate,omitempty"`
	NeedsRadius      bool                `json:"needs_radius,omitempty"`
	Join             *portaljoin.Request `json:"join,omitempty"`
	Note             string              `json:"note"`
}

func automaticKind(a portaljoin.Axis) string {
	c := a.Selected
	if a.Status != "automatic" || c == nil || c.ExplicitOnly || c.Valid < 1 {
		return ""
	}
	return c.Kind
}

func spatialKind(f *Fields) string {
	switch automaticKind(f.Space) {
	case "polygon", "wkt_polygon":
		return "area"
	case "lat_lon", "easting_northing", "geojson", "location", "wkt", "lat_lon_text":
		return "point"
	}
	return ""
}

func automaticMunicipality(f *Fields) bool {
	k := automaticKind(f.Municipality)
	return k == "ine5" || k == "ine6"
}

// Use the finest bucket supported by both sides, never upsample a label.
func commonGrain(a, b *Fields) string {
	grains := []string{"year", "semester", "quarter", "month", "day", "hour"}
	i, j := slices.Index(grains, automaticKind(a.Time)), slices.Index(grains, automaticKind(b.Time))
	if i < 0 || j < 0 {
		return ""
	}
	return grains[min(i, j)]
}

// Modes reports structural compatibility in default preference order. It
// does not require the raw captures and never treats metadata alone as data.
func Modes(left, right Entry) []string {
	a, b := left.Profile, right.Profile
	if left.Status != "sampled" || right.Status != "sampled" || a == nil || b == nil {
		return nil
	}
	spatial := spatialKind(a) != "" && spatialKind(b) != ""
	temporal := commonGrain(a, b) != ""
	municipal := automaticMunicipality(a) && automaticMunicipality(b)
	var modes []string
	if spatial && temporal && a.SpaceTimeRows > 0 && b.SpaceTimeRows > 0 {
		modes = append(modes, "space_time")
	}
	if municipal && temporal && a.MunicipalityTimeRows > 0 && b.MunicipalityTimeRows > 0 {
		modes = append(modes, "municipality_time")
	}
	if spatial {
		modes = append(modes, "space")
	}
	if municipal {
		modes = append(modes, "municipality")
	}
	if temporal {
		modes = append(modes, "time")
	}
	return modes
}

// Compatible never substitutes a weaker predicate when one requested key
// is missing. A radius must be chosen by the caller for two point datasets.
func Compatible(left, right Entry, mode string, radius float64) (Suggestion, bool) {
	if left.DatasetID != "" && left.DatasetID == right.DatasetID && left.Portal == right.Portal ||
		left.CaptureID != "" && left.CaptureID == right.CaptureID ||
		radius != 0 && !(radius >= 1 && radius <= 10000) {
		return Suggestion{}, false
	}
	modes := Modes(left, right)
	if len(modes) == 0 {
		return Suggestion{}, false
	}
	if radius != 0 {
		if spatialKind(left.Profile) != "point" || spatialKind(right.Profile) != "point" || mode != "" && mode != "space_time" && mode != "space" {
			return Suggestion{}, false
		}
		if mode == "" {
			mode = "space"
			if slices.Contains(modes, "space_time") {
				mode = "space_time"
			}
		}
	}
	if mode == "" {
		mode = modes[0]
	} else if !slices.Contains(modes, mode) {
		return Suggestion{}, false
	}
	s := Suggestion{Modes: modes, Mode: mode, Note: "Sample fields are compatible. Check meanings and coverage. A join may return no matches."}
	q := portaljoin.Request{
		Left:             portaljoin.Input{CaptureIDs: []string{left.CaptureID}},
		Right:            portaljoin.Input{CaptureIDs: []string{right.CaptureID}},
		SameMunicipality: mode == "municipality" || mode == "municipality_time",
	}
	if mode == "time" || mode == "space_time" || mode == "municipality_time" {
		s.Grain = commonGrain(left.Profile, right.Profile)
		q.Grain = s.Grain
	}
	if mode == "space" || mode == "space_time" {
		if spatialKind(left.Profile) == "area" || spatialKind(right.Profile) == "area" {
			s.SpatialPredicate = "intersects"
			q.SpatialPredicate = s.SpatialPredicate
		} else if radius == 0 {
			s.NeedsRadius = true
			s.Note += " Supply pair_radius_m from 1 to 10000 for two point samples."
		} else {
			q.PairRadiusM = radius
		}
	}
	if !snapshot.DigestPattern.MatchString(left.CaptureID) || !snapshot.DigestPattern.MatchString(right.CaptureID) {
		s.Note += " Both inputs need saved capture IDs."
	} else if !s.NeedsRadius {
		// Re-select the automatic keys from the verified captures. Never
		// turn a candidate requiring review into an explicit override.
		s.Join = &q
	}
	return s, true
}
