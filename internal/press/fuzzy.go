package press

import (
	"math/bits"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	ocrMinRunes = 5
	ocrMaxRunes = 32
)

// ocrEqual compares normalized tokens. Only an alphabetic query of 5–32
// letters can expand. Dates, street numbers and identifiers stay exact.
// A scan and its inverted index must use this same predicate.
func ocrEqual(query, term string) bool {
	if query == term {
		return true
	}
	// A single edit can change the byte count by at most one UTF-8 rune.
	if len(query) < ocrMinRunes || len(query) > ocrMaxRunes*utf8.UTFMax || len(term) > len(query)+utf8.UTFMax || len(term) < len(query)-utf8.UTFMax {
		return false
	}
	q, t := query, term
	for len(q) > 0 && len(t) > 0 {
		x, n := utf8.DecodeRuneInString(q)
		y, m := utf8.DecodeRuneInString(t)
		if x != y || n != m {
			break
		}
		q, t = q[n:], t[n:]
	}
	if !oneOCREdit(q, t) {
		return false
	}
	// Most vocabulary entries fail the suffix check above.
	n := 0
	for _, r := range query {
		if !unicode.IsLetter(r) {
			return false
		}
		n++
	}
	return n >= ocrMinRunes && n <= ocrMaxRunes
}

// After the common prefix, the entire remaining suffix must agree after
// one edit. Only known letter confusions may introduce a digit in OCR.
func oneOCREdit(q, t string) bool {
	a, n := utf8.DecodeRuneInString(q)
	b, m := utf8.DecodeRuneInString(t)
	x, y := q[n:], t[m:]
	// Distinct final vowels often mark different words in Catalan.
	if x == "" && y == "" && strings.ContainsRune("aeiou", a) && strings.ContainsRune("aeiou", b) {
		return false
	}
	if x == t || (unicode.IsLetter(b) && (q == y || x == y)) {
		return true // omission, extra letter or substitution
	}
	if x == y && b >= '0' && b <= '9' {
		confusions := [...]string{"o", "il", "z", "e", "a", "s", "g", "t", "b", "g"}
		return strings.ContainsRune(confusions[b-'0'], a)
	}
	if n == 0 || m == 0 {
		return false
	}
	for _, pair := range [...]struct {
		one rune
		two string
	}{{'m', "rn"}, {'d', "cl"}, {'w', "vv"}} {
		if a == pair.one && strings.HasPrefix(t, pair.two) && t[2:] == x ||
			b == pair.one && strings.HasPrefix(q, pair.two) && q[2:] == y {
			return true
		}
	}
	// Adjacent transposition of two letters.
	return strings.HasPrefix(x, string(b)) && strings.HasPrefix(y, string(a)) && x[m:] == y[n:]
}

// Each distinct query word needs a different occurrence for mode all.
// Store at most 24 assigned occurrences. A mask records which words an
// occurrence could represent. Reassign an ambiguous earlier occurrence
// when a later one requires its slot.
type ocrCoverage [24]uint32

func (c *ocrCoverage) assign(mask uint32, seen *uint32) bool {
	for mask&^*seen != 0 {
		i := bits.TrailingZeros32(mask &^ *seen)
		*seen |= 1 << i
		if c[i] == 0 || c.assign(c[i], seen) {
			c[i] = mask
			return true
		}
	}
	return false
}

func (f filter) matchOCR(text string) (hits int, excerpts []Excerpt, matched bool, approximateHits int) {
	return f.matchOCRTokens(text, tokenize(text, !f.KeepBreaks))
}

func (f filter) matchOCRTokens(text string, tokens []word) (hits int, excerpts []Excerpt, matched bool, approximateHits int) {
	if len(f.words) == 0 {
		return 0, nil, true, 0
	}
	queries := make([]string, 0, len(f.words))
	exact := make(map[string]uint32, len(f.want))
	for _, w := range f.words {
		if exact[w.term] == 0 {
			exact[w.term] = 1 << len(queries)
			queries = append(queries, w.term)
		}
	}
	var coverage ocrCoverage
	assigned := 0
	cache := map[string]uint32{}
	for i, w := range tokens {
		end := w.hi
		approx := false
		if f.Mode == "phrase" {
			if len(tokens)-i < len(f.words) {
				break
			}
			end = tokens[i+len(f.words)-1].hi
			if end-w.lo > 1024 {
				continue
			}
			ok := true
			for j, q := range f.words {
				term := tokens[i+j].term
				if !ocrEqual(q.term, term) {
					ok = false
					break
				}
				approx = approx || term != q.term
			}
			if !ok {
				continue
			}
		} else {
			if end-w.lo > 1024 {
				continue
			}
			mask := exact[w.term]
			if mask == 0 {
				approx = true
				var cached bool
				if mask, cached = cache[w.term]; !cached {
					for j, term := range queries {
						if ocrEqual(term, w.term) {
							mask |= 1 << j
						}
					}
					cache[w.term] = mask
				}
			}
			if mask == 0 {
				continue
			}
			if f.Mode == "all" && assigned < len(queries) {
				var seen uint32
				if coverage.assign(mask, &seen) {
					assigned++
				}
			}
		}
		hits++
		if approx {
			approximateHits++
		}
		if hits > f.ExcerptOffset && len(excerpts) < 3 {
			e := excerpt(text, w.lo, end)
			e.Approximate = approx
			excerpts = append(excerpts, e)
		}
	}
	return hits, excerpts, hits > 0 && (f.Mode != "all" || assigned == len(queries)), approximateHits
}
