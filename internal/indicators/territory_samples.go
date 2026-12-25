package indicators

import (
	"slices"
	"strings"
	"unicode"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
)

// TerritoryAlignment describes the sets of keys in the two saved pages.
// It never proves identity of a territory's boundaries or a full population.
type TerritoryAlignment struct {
	Status          string `json:"status"`
	Level           string `json:"level,omitempty"`
	Basis           string `json:"basis,omitempty"`
	LeftField       string `json:"left_field,omitempty"`
	RightField      string `json:"right_field,omitempty"`
	LeftLevel       string `json:"left_level,omitempty"`
	RightLevel      string `json:"right_level,omitempty"`
	LeftCount       int    `json:"left_distinct_keys"`
	RightCount      int    `json:"right_distinct_keys"`
	Common          int    `json:"common_keys"`
	LeftUnresolved  int    `json:"left_unresolved_rows"`
	RightUnresolved int    `json:"right_unresolved_rows"`
}

type territorySample struct {
	field, level, basis, system string
	keys                        map[string]bool
	unresolved                  int
	ambiguous                   bool
}

// Prefer municipality over comarca over province. Prefer a code over a
// label at the same level. The choice is fixed for the entire sample.
// Only explicit field names qualify. CODI_ENS is an organization identifier.
// Postal codes and unscoped district or neighbourhood numbers are excluded.
type territoryField struct {
	name, level string
	width       int // 0 for names, -1 for a code with variable width
}

func territoryColumn(portal, name string) territoryField {
	k := catalog.Normalize(name)
	if portal == "idescat" {
		switch name {
		case "MUN":
			return territoryField{name, "municipality", 6}
		case "MUN_label":
			return territoryField{name, "municipality", 0}
		default:
			return territoryField{}
		}
	}
	switch k {
	case "ine5", "codi municipi 5", "codi municipi 5 digits", "codi ine 5 txt", "code commune":
		return territoryField{name, "municipality", 5}
	case "ine6", "codi municipi idescat", "codi idescat municipi", "codi municipi 6", "codi municip 6", "codi municipi 6 digits", "codi ine 6 txt":
		return territoryField{name, "municipality", 6}
	case "codi municipi", "codi de municipi", "codigo municipio", "municipality code", "municipi codi", "codimunicipi", "codimuni", "codimun", "codi municipal", "codi municipi ine", "codi ine municipi", "codigo municipio ine", "codigo ine municipio", "mun ine":
		return territoryField{name, "municipality", -1}
	case "municipi", "municipio", "municipality", "nom municipi", "nommuni", "nommunicipi", "nom mun", "nom muni", "municipi nom", "nombre municipio", "municipality name", "commune", "nom commune", "addresses town":
		return territoryField{name, "municipality", 0}
	case "codi comarca", "codcomarca", "codi comarca idescat", "codi idescat comarca":
		return territoryField{name, "comarca", -1}
	case "comarca", "nom comarca", "nomcomarca":
		return territoryField{name, "comarca", 0}
	case "codi provincia", "codigo provincia", "province code", "codiprov":
		return territoryField{name, "province", -1}
	case "provincia", "province", "nom provincia", "nomprovincia":
		return territoryField{name, "province", 0}
	default:
		return territoryField{}
	}
}

// An unqualified numeric field can belong to another coding system.
// Never apply the Spanish crosswalk to French commune identifiers.
func (f territoryField) key(portal string, v any, index *territoryIndex) (key, basis, system string) {
	s, ok := v.(string)
	if !ok || !clean(s) {
		return "", "", ""
	}
	if f.width == 0 {
		n := catalog.Normalize(s)
		switch n {
		case "unknown", "n a", "na", "nd", "n d", "altres", "otros", "total", "tots", "todos", "no consta", "desconegut", "desconocido", "sense especificar", "null":
			return "", "", ""
		}
		if strings.IndexFunc(n, unicode.IsLetter) < 0 || strings.IndexFunc(s, unicode.IsDigit) >= 0 {
			return "", "", ""
		}
		return n, "name_hints", "label"
	}
	if f.width > 0 && len(s) != f.width {
		return "", "", ""
	}
	if f.level == "municipality" && (portal == "occitanie" || portal == "sncf" || catalog.Normalize(f.name) == "code commune") {
		if len(s) == 5 && s != "00000" && (digitsOnly(s) || (s[:2] == "2A" || s[:2] == "2B") && digitsOnly(s[2:])) {
			return s, "raw_codes", "commune"
		}
		return "", "", ""
	}
	if !digitsOnly(s) || strings.Trim(s, "0") == "" {
		return "", "", ""
	}
	if f.level != "municipality" {
		if len(s) > 2 {
			return "", "", ""
		}
		return s, "raw_codes", f.level
	}
	if len(s) != 5 && len(s) != 6 || s[:2] == "00" || s[:2] > "52" || s[2:5] == "000" {
		return "", "", ""
	}
	if index != nil {
		if code, ok := index.CanonicalMunicipality(s); ok {
			return code, "verified_municipality_codes", "municipality"
		}
		return "", "", ""
	}
	if len(s) == 5 {
		return s, "raw_codes", "municipality5"
	}
	return s, "raw_codes", "municipality6"
}

func digitsOnly(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' }) < 0
}

func (f territoryField) priority() int {
	var rank int
	switch f.level {
	case "municipality":
		rank = 6
	case "comarca":
		rank = 4
	case "province":
		rank = 2
	default:
		return 0
	}
	if f.width == 0 {
		rank--
	}
	return rank
}

func collectTerritories(portal string, rows []map[string]any, index *territoryIndex) territorySample {
	var out territorySample
	fields := map[string]bool{}
	var selected []territoryField
	best := 1
	for _, row := range rows {
		for name := range row {
			if fields[name] || !clean(name) {
				continue
			}
			fields[name] = true
			f := territoryColumn(portal, name)
			rank := f.priority()
			if rank < best {
				continue
			}
			if rank > best {
				best, selected = rank, nil
			}
			selected = append(selected, f)
		}
	}
	if len(selected) == 0 {
		return out
	}
	// A repeated encoding is usable only if the keys agree on every row.
	// Keep the evidence deterministic even when input object order varies.
	slices.SortFunc(selected, func(a, b territoryField) int {
		if a.width != b.width {
			return b.width - a.width
		}
		return strings.Compare(a.name, b.name)
	})
	out.field, out.level = selected[0].name, selected[0].level
	out.keys = map[string]bool{}
	for _, row := range rows {
		key, basis, system := selected[0].key(portal, row[out.field], index)
		for _, other := range selected[1:] {
			k, _, sys := other.key(portal, row[other.name], index)
			if k == key && sys == system {
				continue
			}
			if k == "" || key == "" {
				key = ""
				break
			}
			// A redundant five-digit field may validate the prefix of
			// a six-digit field. Retain all six digits for comparison.
			if system == "municipality6" && sys == "municipality5" && strings.HasPrefix(key, k) {
				continue
			}
			out.ambiguous = true
		}
		if key == "" {
			out.unresolved++
			continue
		}
		if out.system != "" && out.system != system {
			out.ambiguous = true
		}
		out.basis, out.system = basis, system
		out.keys[key] = true
	}
	return out
}

func alignTerritories(a, b territorySample) TerritoryAlignment {
	out := TerritoryAlignment{
		LeftField: a.field, RightField: b.field,
		LeftLevel: a.level, RightLevel: b.level,
		LeftCount: len(a.keys), RightCount: len(b.keys),
		LeftUnresolved: a.unresolved, RightUnresolved: b.unresolved,
	}
	if a.level == b.level {
		out.Level = a.level
	}
	if a.basis == b.basis {
		out.Basis = a.basis
	}
	switch {
	case a.level == "" || b.level == "":
		out.Status = "unknown"
	case a.level != b.level:
		out.Status = "different_levels"
	case a.ambiguous || b.ambiguous:
		out.Status = "ambiguous"
	case len(a.keys) == 0 || len(b.keys) == 0:
		out.Status = "unresolved"
	case a.system != b.system || a.basis != b.basis:
		out.Status = "different_systems"
	default:
		for key := range a.keys {
			if b.keys[key] {
				out.Common++
			}
		}
		switch {
		case a.unresolved+b.unresolved > 0:
			out.Status = "partial_keys"
		case out.Common == 0:
			out.Status = "disjoint_keys"
		case out.Common == len(a.keys) && out.Common == len(b.keys):
			out.Status = "same_keys"
		default:
			out.Status = "overlapping_keys"
		}
	}
	return out
}
