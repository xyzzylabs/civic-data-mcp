package history

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
)

// These are the municipality names and INE codes for the 15 reviewed city
// packs, checked against ICGC wpyq-we8x. See docs/power.md for the source hash.
// A modern code describes a name match only. Historical boundaries may differ.
const entityRegisterURL = "https://analisi.transparenciacatalunya.cat/d/wpyq-we8x"
const entityRegisterDate = "2026-12-23"

var reviewedMunicipalities = []Municipality{
	{Name: "Badalona", Code: "08015"}, {Name: "Barcelona", Code: "08019"},
	{Name: "Granollers", Code: "08096"}, {Name: "l'Hospitalet de Llobregat", Code: "08101"},
	{Name: "Mataró", Code: "08121"}, {Name: "Sabadell", Code: "08187"},
	{Name: "Sant Cugat del Vallès", Code: "08205"}, {Name: "Terrassa", Code: "08279"},
	{Name: "Vic", Code: "08298"}, {Name: "Vilanova i la Geltrú", Code: "08307"},
	{Name: "Girona", Code: "17079"}, {Name: "Olot", Code: "17114"},
	{Name: "Lleida", Code: "25120"}, {Name: "Reus", Code: "43123"}, {Name: "Tarragona", Code: "43148"},
}

// These names are attested for the municipalities themselves. Neither a
// province of the same name nor a historical boundary is a match key.
var municipalVariants = map[string]Entity{
	"17079": {Name: "Gerona", URL: "https://www.boe.es/eli/es/l/1992/02/28/2", AccessDate: "2026-12-25"},
	"25120": {Name: "Lérida", URL: "https://www.boe.es/eli/es/l/1992/02/28/2", AccessDate: "2026-12-25"},
	"08279": {Name: "Tarrasa", URL: "https://www.ine.es/intercensal/intercensal.do?L=0&btnBuscarDenom=Submit+selection&cmbTipoBusq=0&search=1&textoMunicipio=tarrasa", AccessDate: "2026-12-25"},
}

type entityPlace struct {
	Municipality
	basis   string
	indexed bool
}

type entityIndex struct {
	places   map[string]entityPlace
	maxWords int
}

func newEntityIndex(rows []Municipality) *entityIndex {
	if len(rows) == 0 {
		rows = reviewedMunicipalities
	}
	x := &entityIndex{places: make(map[string]entityPlace)}
	add := func(name string, m Municipality, basis string, indexed bool) {
		key := catalog.Normalize(name)
		if old, ok := x.places[key]; ok {
			if old.Code != m.Code {
				x.places[key] = entityPlace{}
			}
			return
		}
		x.places[key] = entityPlace{m, basis, indexed}
		x.maxWords = max(x.maxWords, len(strings.Fields(key)))
	}
	for _, m := range rows {
		add(m.Name, m, "official_name", false)
		// Catalan catalogues can invert a leading article ("Garriga, la").
		for _, article := range []string{"el ", "la ", "les ", "els ", "l'"} {
			if tail, ok := strings.CutPrefix(m.Name, article); ok {
				add(tail+", "+article, m, "alias", true)
				if strings.Contains(tail, " ") {
					add(tail, m, "alias", false)
				}
				break
			}
		}
		if alias, ok := municipalVariants[m.Code]; ok {
			add(alias.Name, m, "alias", false)
		}
	}
	return x
}

var entityWords = regexp.MustCompile(`[\p{L}\p{M}\p{N}]+`)

type entityTokens struct {
	text    string
	offsets [][]int
	keys    []string
}

func entityTokenize(s string) entityTokens {
	t := entityTokens{text: s, offsets: entityWords.FindAllStringIndex(s, -1)}
	for _, pos := range t.offsets {
		t.keys = append(t.keys, catalog.Normalize(s[pos[0]:pos[1]]))
	}
	return t
}
func (t entityTokens) surface(i, j int) string { return t.text[t.offsets[i][0]:t.offsets[j-1][1]] }
func (t entityTokens) key(i int) string {
	if i < 0 || i >= len(t.keys) {
		return ""
	}
	return t.keys[i]
}
func (t entityTokens) gap(i int) string {
	if i <= 0 || i >= len(t.keys) {
		return ""
	}
	return strings.TrimSpace(t.text[t.offsets[i-1][1]:t.offsets[i][0]])
}
func (t entityTokens) phrase(i, j int, indexed bool) bool {
	return t.placePhrase(i, j, indexed, "")
}

func (t entityTokens) placePhrase(i, j int, indexed bool, official string) bool {
	for k := i + 1; k < j; k++ {
		if indexed && k == j-1 {
			return t.gap(k) == ","
		}
		switch t.gap(k) {
		case ",":
			if !strings.Contains(official, ",") {
				return false
			}
		case "", "-", "’", "'", "·", "‐", "‑":
		default:
			return false
		}
	}
	return !indexed
}

func (x *entityIndex) place(t entityTokens, i int) (entityPlace, int) {
	for j := min(i+x.maxWords, len(t.keys)); j > i; j-- {
		p := x.places[strings.Join(t.keys[i:j], " ")]
		if p.Code != "" && t.placePhrase(i, j, p.indexed, p.Name) {
			return p, j
		}
	}
	return entityPlace{}, i
}

func entityOneOf(word, options string) bool {
	return word != "" && strings.Contains(" "+options+" ", " "+word+" ")
}

// Prefer silence for words that are plausible surnames, ordinary vocabulary,
// provinces, roads or districts. Coverage can explicitly name a small town.
func (x *entityIndex) plausiblePlace(t entityTokens, field string, i, j int) bool {
	before, after := t.key(i-1), t.key(j)
	if t.gap(i) != "" && t.gap(i) != "’" && t.gap(i) != "'" {
		before = ""
	}
	if entityOneOf(before, "de del d of") && t.gap(i) != "," {
		before = t.key(i - 2)
	}
	if entityOneOf(before, "provincia province prov districte distrito comarca carrer calle avinguda avenida passeig paseo carretera placa plaza carrero via rambla ronda marques comte conde bisbe camp metropolitana area batlle alcalde") ||
		entityOneOf(after, "provincia prov province county comarca region street avenue road") {
		return false
	}
	if strings.Contains(t.gap(i), "/") || t.gap(j) == "/" || t.gap(i) == "@" {
		return false
	}
	first := t.key(i)
	if first == "les" && j == i+1 && len(t.keys) > 1 {
		return false
	}
	if field == "coverage" {
		// Street labels such as "Garcia Fària, Parc (Barcelona)" and
		// district qualifiers may themselves contain modern town names.
		if i > 0 && t.gap(i) == "" && !entityOneOf(before, "ciutat ciudad municipi municipio city") {
			if !entityOneOf(before, "i y and") || i < 2 {
				return false
			}
			if _, end := x.place(t, 0); end != i-1 {
				return false
			}
		}
		if j < len(t.keys) && t.gap(j) == "" {
			if !entityOneOf(after, "i y and") {
				return false
			}
			if _, end := x.place(t, j+1); end <= j+1 {
				return false
			}
		}
		if j < len(t.keys) && t.gap(j) == "," && entityOneOf(after, "parc parque park placa plaza square carrer calle avenue passeig paseo gardens jardins jardines") {
			return false
		}
		return true
	}
	if entityOneOf(first, "la el els les l") && j > i+1 {
		i++
	}
	r, _ := utf8.DecodeRuneInString(t.surface(i, j))
	if !unicode.IsUpper(r) {
		return false
	}
	if j > i+1 {
		return true
	}
	if entityOneOf(before, "municipi municipio ciutat ciudad town city vila poble") {
		return true
	}
	if entityOneOf(t.key(i), "roses pau garcia carme quart seva salt sort les angles bot artes ponts das tona aspa cava malla pals rubio valls prades renau avinyo berga querol pera mollo espot amer conesa artesa riba mora") {
		return false
	}
	if entityOneOf(t.key(i), "barcelona girona gerona lleida lerida tarragona badalona sabadell mataro granollers igualada manresa reus blanes ripoll olot sitges figueres terrassa tarrasa") {
		return true
	}
	return entityOneOf(t.key(i-1), "a en de desde des in from near cap fins") || field == "subjects" && len(t.keys) == 1
}

func (x *entityIndex) extractEntities(field, text string) []Entity {
	role := "mention"
	switch field {
	case "titles", "subjects":
	case "creators":
		role = "creator"
	case "publishers":
		role = "publisher"
	case "coverage":
		role = "coverage"
	default:
		return nil
	}
	t := entityTokenize(text)
	structured := field == "creators" || field == "publishers"
	var out []Entity
	for i := 0; i < len(t.keys); {
		if end := x.organization(t, i, structured); end > i {
			s := t.surface(i, end)
			if structured && i == 0 && end == len(t.keys) && !strings.ContainsAny(text, ";|<>@/") {
				s = strings.TrimSpace(text)
			}
			out = append(out, Entity{Field: field, Text: s, Name: strings.ReplaceAll(strings.Join(strings.Fields(s), " "), "’", "'"), Kind: "organization", Role: role, Basis: "organization_pattern"})
			i = end
			continue
		}
		if structured {
			i++
			continue
		}
		p, j := x.place(t, i)
		if j == i {
			i++
			continue
		}
		if x.plausiblePlace(t, field, i, j) {
			exact := t.surface(i, j)
			if p.indexed && strings.HasPrefix(p.Name, "l'") {
				if r, _ := utf8.DecodeRuneInString(t.text[t.offsets[j-1][1]:]); r == '’' || r == '\'' {
					exact += string(r)
				}
			}
			out = append(out, Entity{Field: field, Text: exact, Kind: "municipality", Name: p.Name, Code: p.Code, Role: role, Basis: p.basis, URL: entityRegisterURL, AccessDate: entityRegisterDate})
		}
		i = j
	}
	return out
}

// Match institutional labels only. This is a lexical observation, not an
// authority-file identity or a claim that an institution operated at a place.
var institutionLabels = []string{
	"Generalitat de Catalunya", "Generalidad de Cataluña", "Biblioteca de Catalunya",
	"Filmoteca de Catalunya", "Arxiu Nacional de Catalunya", "Memòria Digital de Catalunya",
	"Institut Cartogràfic i Geològic de Catalunya", "Institut Cartogràfic de Catalunya",
	"Centre Excursionista de Catalunya", "Institut d'Estudis Catalans",
	"Universitat Autònoma de Barcelona", "Universitat Politècnica de Catalunya",
	"Universitat Pompeu Fabra", "Universitat Oberta de Catalunya", "Universitat Rovira i Virgili",
	"Barcelona City Council", "Futbol Club Barcelona", "FC Barcelona", "Barcelona Cicle de l'Aigua",
	"Arxiu Històric de la Ciutat de Barcelona", "Museu Nacional d'Art de Catalunya",
	"Àrea Metropolitana de Barcelona", "Comisiones Obreras de Cataluña", "Comisiones Obreras", "Partido Socialista Unificado de Cataluña",
	"Observatori Fabra", "Parlament de Catalunya", "Govern de Catalunya",
}

var localInstitutions = []string{
	"ajuntament de", "ajuntament d", "ayuntamiento de", "diputacio de", "diputacion de", "universitat de", "universitat d",
	"universidad de", "university of", "arxiu municipal de", "arxiu historic de", "arxiu municipal d", "archivo municipal de",
	"biblioteca municipal de", "museu d historia de", "cambra de comerc de", "banc de", "banco de", "diocesi de",
	"comisiones obreras de", "club de", "bisbat de", "diari de",
}

func (x *entityIndex) organization(t entityTokens, i int, structured bool) int {
	// In creator/publisher fields use the whole attributed body when it has
	// an institutional head. Do not treat arbitrary personal names as bodies.
	if structured && i == 0 && len(t.keys) >= 2 && len(t.keys) <= 18 && !strings.ContainsAny(t.text, ";|<>@/") {
		first := t.key(0)
		if entityOneOf(first, "ajuntament ayuntamiento diputacio diputacion arxiu archivo universitat universidad university centre fundacio fundacion associacio asociacion institut instituto museu museo biblioteca filmoteca generalitat agencia consell consorci sindicat ateneu ateneo agrupacio comissions comisiones partit partido departament gerencia servei editorial llibreria libreria impremta imprenta edicions ediciones escola academia cambra cooperativa societat sociedad") ||
			(first == "catalunya" && t.key(1) == "servei") ||
			(first == "dgpc" && t.key(1) == "servei") ||
			strings.HasSuffix(strings.Join(t.keys, " "), " s a") {
			return len(t.keys)
		}
	}
	best := i
	for _, prefix := range institutionPrefixes[t.key(i)] {
		n := len(prefix)
		if i+n >= len(t.keys) || !slices.Equal(t.keys[i:i+n], prefix) || !t.phrase(i, i+n+1, false) {
			continue
		}
		if _, j := x.place(t, i+n); j > i+n && !entityOneOf(t.key(j), "provincia province prov") {
			best = max(best, j)
		}
	}
	for _, label := range organizationKeys[t.key(i)] {
		end := i + len(label)
		if end > len(t.keys) || !slices.Equal(t.keys[i:end], label) || !t.phrase(i, end, false) {
			continue
		}
		best = max(best, end)
	}
	return best
}

var organizationKeys = func() map[string][][]string {
	labels := slices.Clone(institutionLabels)
	for _, pair := range organizationPairs {
		for _, name := range []string{pair.name, pair.variant} {
			if !slices.Contains(labels, name) {
				labels = append(labels, name)
			}
		}
	}
	return indexOrganizations(labels)
}()
var institutionPrefixes = indexOrganizations(localInstitutions)

func indexOrganizations(labels []string) map[string][][]string {
	all := make(map[string][][]string)
	for _, label := range labels {
		words := strings.Fields(catalog.Normalize(label))
		all[words[0]] = append(all[words[0]], words)
	}
	return all
}
