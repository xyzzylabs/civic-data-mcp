package catalog

import (
	"strings"
	"unicode"
)

// Fold the diacritics used by the pilot languages and treat punctuation as
// word breaks. Preserve source strings in the response.
func normalize(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch r {
		case 'à', 'á':
			r = 'a'
		case 'è', 'é':
			r = 'e'
		case 'í', 'ï':
			r = 'i'
		case 'ò', 'ó':
			r = 'o'
		case 'ú', 'ü':
			r = 'u'
		case 'ç':
			r = 'c'
		case 'ñ':
			r = 'n'
		}
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			r = ' '
		}
		b.WriteRune(r)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func (d Dataset) match(q string, lang string) (reason, matched string) {
	switch q {
	case normalize(d.ID):
		return "dataset_id", d.ID
	case normalize(d.Name):
		return "original_name", d.Name
	case normalize(d.Title):
		return "original_title", d.Title
	}
	short := strings.TrimSuffix(strings.TrimPrefix(q, "barcelona "), " barcelona")
	for _, a := range d.Aliases[lang] {
		if n := normalize(a); n == q || n == short {
			return "alias", a
		}
	}
	return "", ""
}
