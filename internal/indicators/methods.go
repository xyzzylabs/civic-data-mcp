package indicators

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"strings"
)

// Only whole, curated labels may align different reviewed contracts. Do not
// erase punctuation, versions, weights, qualifiers or arbitrary accents in
// identifiers. Free text and method IDs outside this dictionary stay exact.
func methodAlias(s string) string {
	switch strings.ToLower(s) {
	case "arithmetic mean", "mitjana aritmètica", "media aritmética", "moyenne arithmétique":
		return "arithmetic_mean"
	case "weighted arithmetic mean", "mitjana aritmètica ponderada", "media aritmética ponderada", "moyenne arithmétique pondérée":
		return "weighted_arithmetic_mean"
	case "median", "mediana", "médiane":
		return "median"
	case "sum", "suma", "somme":
		return "sum"
	case "distinct count", "count distinct", "recompte de valors diferents", "recuento de valores distintos", "nombre de valeurs distinctes":
		return "distinct_count"
	case "row count", "recompte de files", "recuento de filas", "nombre de lignes":
		return "row_count"
	case "minimum", "mínim", "mínimo":
		return "minimum"
	case "maximum", "màxim", "máximo":
		return "maximum"
	}
	return ""
}
func sameMethod(a, b string) bool {
	return a == b || methodAlias(a) != "" && methodAlias(a) == methodAlias(b)
}

type MethodMatch struct {
	Status     string   `json:"status"`
	Left       string   `json:"left,omitempty"`
	Right      string   `json:"right,omitempty"`
	Alias      string   `json:"shared_alias,omitempty"`
	LeftScope  string   `json:"left_scope_hint,omitempty"`
	RightScope string   `json:"right_scope_hint,omitempty"`
	Reasons    []string `json:"reasons,omitempty"`
}

// Candidate hints describe the field or the subject in its title. They
// never feed the calculation or the reviewed-contract equality test.
func operationHint(field string) string {
	var result string
	for _, word := range strings.Fields(fieldKey(field)) {
		var op string
		switch word {
		case "mean", "average", "mitjana", "media", "moyenne":
			op = "mean"
		case "median", "mediana", "mediane":
			op = "median"
		case "maximum", "maxima", "maxim", "maximo", "max":
			op = "maximum"
		case "minimum", "minima", "minim", "minimo":
			op = "minimum"
		case "sum", "suma", "somme":
			op = "sum"
		case "acumulada", "acumulat", "acum", "cumulative", "acumulado":
			op = "cumulative"
		case "ponderada", "ponderado", "weighted", "ponderee":
			return ""
		default:
			continue
		}
		if result != "" && result != op {
			return ""
		}
		result = op
	}
	return result
}

func scopeHint(title, id string) string {
	var scope string
	for _, word := range strings.Fields(catalog.Normalize(title)) {
		var tag string
		switch id {
		case "area", "length", "perimeter":
			switch word {
			case "forestals", "forestal", "forestry", "forest", "forestiers":
				tag = "forestry"
			case "cultius", "cultivos", "crops", "cultures":
				tag = "crops"
			case "empreses", "empresas", "businesses", "entreprises":
				tag = "businesses"
			case "urbanistic", "urbanisme", "urbanismo":
				tag = "urban_planning"
			case "esportius", "esportives", "deportivas", "sports", "sportifs":
				tag = "sports"
			case "sigpac":
				tag = "agricultural_parcels"
			}
		case "consumption", "energy":
			switch word {
			case "electricitat", "electrica", "electricity", "electricite", "electric":
				tag = "electricity"
			case "gas":
				tag = "gas"
			case "water", "aigua", "agua", "eau":
				tag = "water"
			}
		case "mass_per_resident_year", "mass_per_resident_day", "separate_collection_mass_per_resident_year":
			switch word {
			case "residus", "residuos", "dechets", "waste":
				tag = "waste"
			}
		}
		if tag == "" {
			continue
		}
		if scope != "" && scope != tag {
			return ""
		}
		scope = tag
	}
	return scope
}

func reviewedMethods(a, b Definition) MethodMatch {
	m := MethodMatch{Left: a.Method, Right: b.Method, Status: "same_contract"}
	if a.Method != b.Method && sameMethod(a.Method, b.Method) {
		m.Alias = methodAlias(a.Method)
	}
	for _, issue := range differences(a, b) {
		switch issue {
		case "unit_differs", "territory_level_differs", "indicator_differs":
			continue
		default:
			m.Reasons = append(m.Reasons, issue)
		}
	}
	if a.Descriptive || b.Descriptive || a.Method == "" || b.Method == "" {
		m.Status = "unknown"
	} else if len(m.Reasons) > 0 {
		m.Status = "different_contract"
	}
	return m
}

func compareMethodHints(a, b measureHint) MethodMatch {
	x, y := a.measure, b.measure
	m := MethodMatch{Status: "unknown", Left: a.operation, Right: b.operation, LeftScope: a.scope, RightScope: b.scope}
	if a.scope != "" && b.scope != "" && a.scope != b.scope {
		m.Reasons = append(m.Reasons, "subject_hint_differs")
	}
	if a.operation != "" && b.operation != "" {
		if a.operation != b.operation {
			m.Reasons = append(m.Reasons, "operation_hint_differs")
		} else {
			m.Status = "same_operation_hint"
		}
	}
	if x.Method != "" && y.Method != "" {
		m.Left, m.Right = x.Method, y.Method
		if !sameMethod(x.Method, y.Method) {
			m.Reasons = append(m.Reasons, "method_differs")
		} else {
			m.Status = "same_method_hint"
		}
	}
	for _, v := range [][3]string{{"quality", x.Quality, y.Quality}, {"universe", x.Universe, y.Universe}, {"grain", x.Grain, y.Grain}} {
		if v[1] != "" && v[2] != "" && v[1] != v[2] {
			m.Reasons = append(m.Reasons, v[0]+"_differs")
		}
	}
	if len(m.Reasons) > 0 {
		m.Status = "conflicting_hints"
	}
	return m
}
