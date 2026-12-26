package history

import (
	_ "embed"
	"encoding/json"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
)

//go:embed streets.json
var streetNames []byte

type rename struct {
	Period
	Former     string `json:"former"`
	Current    string `json:"current"`
	Code       string `json:"code"`
	URL        string `json:"url"`
	AccessDate string `json:"access_date"`
}

type streetIndex struct {
	names    map[string]Entity
	byCode   map[string][]rename
	maxWords map[string]int
}

func newStreetIndex(rows map[string]registerRow) (*streetIndex, error) {
	var reviewed []rename
	if err := json.Unmarshal(streetNames, &reviewed); err != nil {
		return nil, err
	}
	x := &streetIndex{names: map[string]Entity{}, maxWords: map[string]int{}, byCode: map[string][]rename{}}
	add := func(name string, e Entity) {
		key := catalog.Normalize(name)
		first, _, _ := strings.Cut(key, " ")
		e.Kind = "street"
		e.Text = name
		e.Role = "mention"
		if v, ok := x.names[key]; ok && v.Code != e.Code {
			// A spelling shared by different roads cannot choose a city code.
			e = Entity{Kind: "street", Role: "mention", Basis: "ambiguous", Name: key}
		}
		x.names[key] = e
		x.maxWords[first] = max(x.maxWords[first], len(strings.Fields(key)))
	}
	for i := range reviewed {
		v := &reviewed[i]
		if row, ok := rows[v.Code]; len(rows) > 0 && (!ok || row.name != v.Current) {
			return nil, invalid("street register and reviewed names disagree")
		}
		x.byCode[v.Code] = append(x.byCode[v.Code], *v)
		e := Entity{Period: v.period(), Code: v.Code, Name: v.Current, Basis: "former_name", URL: v.URL, AccessDate: v.AccessDate}
		add(v.Former, e)
		e.Period = nil
		e.Basis = "current_name"
		add(v.Current, e)
	}
	// The reviewed register has one longer current name sharing an
	// entire former prefix. Reserve it even in the optional-register fallback.
	if len(rows) == 0 {
		add("Carrer de Santa Magdalena Sofia", Entity{Code: "317109", Name: "Carrer de Santa Magdalena Sofia", Basis: "official_name", URL: references[0].URL, AccessDate: references[0].Access})
	}
	// The public name card and the register use different full labels.
	add("La Rambla", Entity{Code: "034308", Name: "Carrer la Rambla", Basis: "current_name", URL: "https://www.barcelona.cat/nomenclator/ca/rambla-la", AccessDate: "2026-12-25"})
	for _, r := range rows {
		add(r.name, Entity{Code: r.code, Name: r.name, Basis: "official_name", URL: references[0].URL, AccessDate: references[0].Access})
	}
	return x, nil
}

func (x *streetIndex) extract(field, text string) []Entity {
	var out []Entity
	x.visit(field, text, func(e Entity, _ int) bool { out = append(out, e); return true })
	return out
}

func (x *streetIndex) visit(field, text string, fn func(Entity, int) bool) {
	t := entityTokenize(text)
	for i := 0; i < len(t.keys); i++ {
		for j := min(i+x.maxWords[t.key(i)], len(t.keys)); j >= i+2; j-- {
			key := strings.Join(t.keys[i:j], " ")
			e, ok := x.names[key]
			if !ok {
				continue
			}
			// Do not consume the article in "la Rambla del Poblenou".
			// The following, longer name may have its own register code.
			if key == "la rambla" && ((j < len(t.keys) && t.gap(j) == "" && entityOneOf(t.key(j), "de del dels d")) || (i >= 3 && t.key(i-3) == "carrer" && t.key(i-2) == "nou" && t.key(i-1) == "de" && t.gap(i) == "")) {
				continue
			}
			// Lowercase "a" in "Gran Via a Barcelona" is a preposition.
			if key == "gran via a" && t.surface(j-1, j) != "A" {
				continue
			}
			surface := t.surface(i, j)
			// Honor punctuation in the register (an initial, a parenthesized
			// qualifier or an apposition), without joining unrelated clauses.
			if strings.HasSuffix(e.Text, ")") && strings.HasPrefix(text[t.offsets[j-1][1]:], ")") {
				surface += ")"
			}
			if !t.phrase(i, j, false) && !strings.EqualFold(surface, e.Text) {
				continue
			}
			e.Text, e.Field = surface, field
			if field == "coverage" {
				e.Role = "coverage"
			}
			if !fn(e, t.offsets[i][0]) {
				return
			}
			i = j - 1
			break
		}
	}
}
