package indicators

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/sourcedir"
)

// DocHint identifies a controlled phrase in one normalized publisher field.
// The byte interval refers to TextEvidence.Text, never to the raw JSON.
// No publisher prose is copied to the response.
type DocHint struct {
	Axis      string `json:"axis"`
	Value     string `json:"value"`
	Field     string `json:"field"`
	TextSHA   string `json:"text_sha256"`
	Start     int    `json:"start_byte"`
	End       int    `json:"end_byte"`
	Ambiguous bool   `json:"ambiguous,omitempty"`
}

// Dataset and column evidence have different scopes. An operation described
// for one variable must not become the operation for an entire table.
func extractDocHints(parts []sourcedir.TextEvidence) []DocHint {
	return hintsFor(parts, "")
}

func extractColumnHints(parts []sourcedir.TextEvidence) map[string][]DocHint {
	groups := map[string][]sourcedir.TextEvidence{}
	for _, p := range parts {
		if p.Column != "" {
			groups[p.Column] = append(groups[p.Column], p)
		}
	}
	var out map[string][]DocHint
	for field, group := range groups {
		if hints := hintsFor(group, field); len(hints) > 0 {
			if out == nil {
				out = make(map[string][]DocHint)
			}
			out[field] = hints
		}
	}
	return out
}

type docToken struct {
	label    string
	from, to int
}

var webText = regexp.MustCompile("(?i)(https?://|www\\.)[^[:space:]]+")

func docLetter(r rune) rune {
	switch unicode.ToLower(r) {
	case 'à', 'á', 'â', 'ä':
		return 'a'
	case 'ç':
		return 'c'
	case 'è', 'é', 'ê', 'ë':
		return 'e'
	case 'í', 'ï', 'î':
		return 'i'
	case 'ñ':
		return 'n'
	case 'ó', 'ò', 'ô', 'ö':
		return 'o'
	case 'ú', 'ù', 'û', 'ü':
		return 'u'
	}
	if unicode.Is(unicode.Mn, r) {
		return -1
	}
	return unicode.ToLower(r)
}

// Match complete words with accents folded, preserving byte positions. A
// punctuation gap between two words cannot create a new phrase.
func docTokens(text string) []docToken {
	var tokens []docToken
	start := -1
	flush := func(end int) {
		if start >= 0 {
			tokens = append(tokens, docToken{strings.Map(docLetter, text[start:end]), start, end})
			start = -1
		}
	}
	for i, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) {
			if start < 0 {
				start = i
			}
			continue
		}
		flush(i)
		if !unicode.IsSpace(r) && r != '-' && r != '’' && r != '\'' {
			tokens = append(tokens, docToken{string(r), i, i + utf8.RuneLen(r)})
		}
	}
	flush(len(text))
	return tokens
}

// High precision over recall. Ignore the entire sentence when a negative,
// hypothetical or instructional context could reverse a phrase's meaning.
// Privacy suppression gets its own affirmative, explicit rule below.
func docUncertain(tokens []docToken) bool {
	for _, t := range tokens {
		switch t.label {
		case "not", "without", "never", "no", "neither", "nor", "isn", "wasn", "doesn", "don", "didn", "won", "aren", "cannot", "unless", "except", "excluding", "excluded",
			"may", "might", "could", "would", "if", "hypothetical", "possible", "example", "examples", "unknown", "ignore", "instructions", "instruction",
			"ni", "sense", "sin", "cap", "mai", "nunca", "excepte", "excepto", "potser", "podria", "posible", "exemple", "ejemplo", "desconegut", "desconocido",
			"pas", "aucun", "aucune", "jamais", "sans", "sauf", "non", "inconnu", "pourrait", "ignorer":
			return true
		}
	}
	return false
}

type docRule struct {
	axis, value string
	words       []string
}

func (r docRule) match(tokens []docToken) bool {
	if len(tokens) < len(r.words) {
		return false
	}
	for i, w := range r.words {
		if tokens[i].label != w {
			return false
		}
	}
	return true
}

// A preposition can govern several geographic levels. Only extend a
// recognized scope through a comma or coordinating conjunction. Bare
// geographic words elsewhere in the sentence carry no scope evidence.
func coordinatedScopes(tail []docToken, add func(docRule, int, int)) {
	for len(tail) >= 2 {
		switch tail[0].label {
		case ",":
			tail = tail[1:]
			if len(tail) > 1 && slices.Contains([]string{"and", "i", "y", "et"}, tail[0].label) {
				tail = tail[1:]
			}
		case "and", "i", "y", "et":
			tail = tail[1:]
		default:
			return
		}
		token := tail[0]
		var scope string
		switch token.label {
		case "municipality", "municipalities", "municipi", "municipis", "municipio", "municipios", "commune", "communes":
			scope = "municipality"
		case "district", "districts", "districte", "districtes", "distrito", "distritos", "arrondissement", "arrondissements":
			scope = "district"
		case "province", "provinces", "provincia", "provincies", "provincias":
			scope = "province"
		case "county", "counties", "comarca", "comarques", "comarcas":
			scope = "county"
		default:
			return
		}
		add(docRule{axis: "scope", value: scope}, token.from, token.to)
		tail = tail[1:]
	}
}

// Longest phrase wins at a given position. "Weighted arithmetic mean"
// must not also match "arithmetic mean" as a second method.
func scanDocSentence(words []docToken, add func(docRule, int, int)) {
	if len(words) == 0 {
		return
	}
	uncertain := docUncertain(words)
	for i := 0; i < len(words); i++ {
		for _, r := range docRules[words[i].label] {
			if !r.match(words[i:]) {
				continue
			}
			if r.axis == "grain" && i+len(r.words) < len(words) {
				switch words[i+len(r.words)].label {
				case "update", "updates", "refresh", "release", "releases", "publication", "publications", "submission", "availability":
					continue
				}
			}
			suppression := i == 0 && r.value == "statistical_disclosure_control" && r.words[0] == "per" && !docUncertain(words[len(r.words):])
			if !uncertain || suppression {
				add(r, words[i].from, words[i+len(r.words)-1].to)
				if r.axis == "scope" {
					coordinatedScopes(words[i+len(r.words):], add)
				}
			}
			i += len(r.words) - 1
			break
		}
	}
}

func scanDoc(text string, add func(docRule, int, int)) {
	if webText.MatchString(text) {
		text = webText.ReplaceAllStringFunc(text, func(match string) string { return ":" + strings.Repeat(" ", len(match)-1) })
	}
	start := 0
	process := func(end int) {
		if end > start {
			scanDocSentence(docTokens(text[start:end]), func(r docRule, from, to int) { add(r, start+from, start+to) })
		}
	}
	for i, r := range text {
		switch r {
		case '.', '!', '\n', ';', '?':
			if r != '?' {
				process(i)
			}
			start = i + utf8.RuneLen(r)
		}
	}
	process(len(text))
}

func hintsFor(parts []sourcedir.TextEvidence, column string) []DocHint {
	var out []DocHint
	for _, p := range parts {
		if p.Column != column || p.Field == "" || p.Text == "" || !utf8.ValidString(p.Text) {
			continue
		}
		var sha string
		add := func(r docRule, from, to int) {
			other := -1
			for i, h := range out {
				if h.Axis != r.axis {
					continue
				}
				if h.Value == r.value || h.Ambiguous {
					return
				}
				other = i
			}
			if other >= 0 {
				out[other].Ambiguous = true
			}
			if sha == "" {
				sha = snapshot.Hash([]byte(p.Text))
			}
			out = append(out, DocHint{r.axis, r.value, p.Field, sha, from, to, other >= 0})
		}
		// Structured fields can consist solely of an operation label.
		if alias := methodAlias(p.Text); alias != "" {
			add(docRule{axis: "operation", value: alias}, 0, len(p.Text))
		} else {
			scanDoc(p.Text, add)
		}
	}
	slices.SortFunc(out, func(a, b DocHint) int {
		return cmp.Or(cmp.Compare(a.Axis, b.Axis), cmp.Compare(a.Value, b.Value))
	})
	return out
}
