package history

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Month spellings found in Catalan and Spanish descriptions, with common
// French and English forms. Preserve original text and byte offsets.
var monthNumber, monthPattern = monthNames()

func monthNames() (map[string]int, string) {
	names := map[string]int{}
	var words []string
	for i, group := range []string{
		"gener gen enero ene january jan janvier janv",
		"febrer feb febrero february février fevrier févr fevr",
		"març marzo mar march mars",
		"abril abr april apr avril avr",
		"maig mayo may mai",
		"juny junio jun june juin",
		"juliol julio jul july juillet juil",
		"agost ago agosto august aug août aout",
		"setembre set septiembre setiembre sep sept september septembre",
		"octubre oct october octobre",
		"novembre noviembre nov november",
		"desembre des diciembre dic december dec décembre déc decembre",
	} {
		for _, s := range strings.Fields(group) {
			words = append(words, s)
			names[s] = i + 1
		}
	}
	// Prefer full names over their abbreviations at the same offset.
	slices.SortFunc(words, func(a, b string) int { return len(b) - len(a) })
	return names, "(" + strings.Join(words, "|") + `)\.?`
}

const (
	yearPart    = `(1[0-9]{3}|20[0-9]{2})`
	smallNumber = `([0-9]{1,2})`
	space       = `[\s\x{00a0}]+`
	of          = space + `(?:(?:de|del|de l['’]any|del año)` + space + `|d['’]\s*)?`
	joiner      = `\s*(?:[-‐‑‒–—−]|/|(?:a|al|fins a|fins al|to|au)` + space + `)\s*`
)

// Each letter in a date layout describes one capture. Capital Y, M and D
// mark range endpoints. Longer matches consume
// their entire span even when invalid, so a bad date cannot yield a year.
type dateRule struct {
	layout string
	re     *regexp.Regexp
}

func rule(layout, pattern string) dateRule {
	return dateRule{layout, regexp.MustCompile("(?i)" + pattern)}
}

var dateRules = []dateRule{
	rule("skip", yearPart+`[-/]\d{1,2}[-/]\d{1,2}(?:T|\s+)\d{1,2}:\d\d[0-9:.+Z-]*`),
	rule("ymd", yearPart+"-"+smallNumber+"-"+smallNumber),
	rule("dmy", smallNumber+`/`+smallNumber+`/`+yearPart),
	rule("dmy", smallNumber+`\.`+smallNumber+`\.`+yearPart),
	rule("dmy", smallNumber+"-"+smallNumber+"-"+yearPart),
	rule("ym", yearPart+`-`+smallNumber+`\b`),
	rule("my", smallNumber+`[-/]`+yearPart),
	rule("ymdMD", yearPart+space+monthPattern+space+smallNumber+joiner+monthPattern+space+smallNumber),
	rule("ymdD", yearPart+space+monthPattern+space+smallNumber+joiner+smallNumber),
	rule("ymd", yearPart+space+monthPattern+space+smallNumber),
	rule("dmDMy", smallNumber+of+monthPattern+joiner+smallNumber+of+monthPattern+of+yearPart),
	rule("dDmy", smallNumber+joiner+smallNumber+of+monthPattern+of+yearPart),
	rule("mMy", monthPattern+joiner+monthPattern+of+yearPart),
	rule("dmy", smallNumber+`(?:r|er|st|nd|rd|th|º|\.º)?`+of+monthPattern+of+yearPart),
	rule("mdy", monthPattern+space+smallNumber+`(?:st|nd|rd|th)?,?`+space+yearPart),
	rule("my", monthPattern+of+yearPart),
	rule("decade", `(?:anys|años|années|dècada de|década de|dècada dels|década de los)`+space+`(1[0-9]{2}0|20[0-9]0)`),
	rule("decade", yearPart+`['’]?s\b`),
	rule("century", `(?:segle|siglo|s\.)\s*([ivx]{1,6})\b`),
	rule("century", `([ivx]{1,6})(?:e|ème)?`+space+`siècle`),
	rule("century", `(1[0-9]|2[01])(?:st|th)`+space+`century`),
	rule("yY", `(?:entre|between)`+space+yearPart+space+`(?:i|y|et|and)`+space+yearPart),
	rule("y", yearPart),
	rule("placeholder", `^/\s*/`+yearPart+`$`),
}

var (
	slashLeft     = regexp.MustCompile(`(?:^|[\s(\[])(?:1\d{3}|20\d\d)(?:-\d\d(?:-\d\d)?)?/$`)
	slashRight    = regexp.MustCompile(`^/(?:1\d{3}|20\d\d)\b`)
	dimensions    = regexp.MustCompile(`(?i)\d\s*[x×]\s*$`)
	dateJoinStart = regexp.MustCompile("(?i)^" + joiner + yearPart)
	dateJoin      = regexp.MustCompile("(?i)^" + joiner + "$")
	nonDatePrefix = regexp.MustCompile(`(?i)(?:^|[^\p{L}\d])(?:id|ref|referència|referencia|signatura|registre|registro|reg|codi|código|code|arxiu|expedient|expediente|isbn|issn|vol|volume|volum|tomo|issue|no|núm|num|número|numero|n[º°o]|n\.º|n|pàg|pág|p|pp|page|pàgina|página|fig|foto|negatiu|imatge|fotografia|fons|inventari|inventario|actualitzat|actualizado|modified|updated|accessed|accessioned)\.?\s*[:#-]?\s*$`)
	nonDateSuffix = regexp.MustCompile(`(?i)^\s*(?:€|%|×|x\s*\d|(?:mm|cm|km|px|m|euros|habitants|habitantes|persones|personas|pàgines|páginas|pages)\b|[.]\d|:\d\d\b)`)
	yearOnly      = regexp.MustCompile("^" + yearPart + "$")
	centuryCue    = regexp.MustCompile(`(?i)(?:segle|siglo|s\.|siècle)`)
	stockMark     = regexp.MustCompile(`(?i)(?:^|[\s(])(?:[a-z]{2,6}[-_:]|\d{3,}[-_:])$`)
	dateTimestamp = regexp.MustCompile(`^([0-9]{4}-[0-9]{2}-[0-9]{2})[Tt ]\d{2}:\d{2}`)
)

func dateWord(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || unicode.IsMark(r)
}

func dateContext(text string, start, end int, layout string) bool {
	before, after := text[:start], text[end:]
	left, _ := utf8.DecodeLastRuneInString(before)
	right, _ := utf8.DecodeRuneInString(after)
	if dateWord(left) || dateWord(right) || strings.ContainsRune("#@=", left) {
		return false
	}
	if left == '/' && !slashLeft.MatchString(before[max(0, len(before)-16):]) || right == '/' && !slashRight.MatchString(after) {
		return false
	}
	prefix := before[max(0, len(before)-16):]
	followsYear := left == '-' && len(before) >= 5 && yearOnly.MatchString(before[len(before)-5:len(before)-1])
	if dimensions.MatchString(prefix) || layout == "y" && !followsYear && stockMark.MatchString(prefix) {
		return false
	}
	// Never extract the numeric component of a shelf mark or filename.
	if (left == '-' || left == '.') && len(before) >= 2 {
		r, _ := utf8.DecodeLastRuneInString(before[:len(before)-1])
		if dateWord(r) && !(left == '.' && layout == "my") && !(left == '-' && unicode.IsDigit(r)) {
			return false
		}
	}
	if (right == '-' || right == '.') && len(after) >= 2 {
		r, _ := utf8.DecodeRuneInString(after[1:])
		if unicode.IsLetter(r) {
			return false
		}
	}
	// Captions such as monument names followed by (1749) may contain
	// inventory numbers. Require a stronger cue than a bare number there.
	if layout == "y" && left == '(' && right == ')' {
		return false
	}
	return !nonDatePrefix.MatchString(before[max(0, len(before)-96):]) && !nonDateSuffix.MatchString(after[:min(len(after), 64)])
}

func dateWindow(y, m, d int) (start, end, precision string) {
	if y < 1000 || y > 2099 || m < 0 || m > 12 || d < 0 || d > 31 || d != 0 && m == 0 {
		return
	}
	first := time.Date(y, time.Month(max(m, 1)), max(d, 1), 0, 0, 0, 0, time.UTC)
	if d != 0 && first.Day() != d {
		return
	}
	last := first
	switch {
	case m == 0:
		last = first.AddDate(1, 0, -1)
		precision = "year"
	case d == 0:
		last = first.AddDate(0, 1, -1)
		precision = "month"
	default:
		precision = "day"
	}
	return first.Format(time.DateOnly), last.Format(time.DateOnly), precision
}

func parseDate(layout string, values []string, field string) Date {
	var result Date
	switch layout {
	case "placeholder":
		if field != "dates" {
			return result
		}
		layout = "y"
	case "yY":
		if values[0] > values[1] {
			return result
		}
		result.Start, result.End, result.Precision = values[0]+"-01-01", values[1]+"-12-31", "range"
		return result
	case "skip":
		return result
	case "decade", "century":
		y, _ := strconv.Atoi(values[0])
		width := 10
		if layout == "century" {
			if y == 0 {
				y = slices.Index([]string{"", "i", "ii", "iii", "iv", "v", "vi", "vii", "viii", "ix", "x", "xi", "xii", "xiii", "xiv", "xv", "xvi", "xvii", "xviii", "xix", "xx", "xxi"}, strings.ToLower(values[0]))
			}
			if y < 1 || y > 21 {
				return result
			}
			y, width = (y-1)*100+1, 100
		} else if y%10 != 0 {
			return result
		}
		result.Start = time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
		result.End = time.Date(y+width-1, 12, 31, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
		result.Precision = layout
		return result
	}
	var y, m, d, m2, d2 int
	for j, part := range values {
		n, err := strconv.Atoi(part)
		if err != nil {
			n = monthNumber[strings.ToLower(part)]
		}
		// A few collection date fields explicitly use 00 for an unknown
		// component. Preserve the coarser period only in structured dates.
		if n == 0 && (field != "dates" || layout != "dmy" || part != "00") {
			return result
		}
		switch layout[j] {
		case 'y':
			y = n
		case 'm':
			m = n
		case 'd':
			d = n
		case 'M':
			m2 = n
		case 'D':
			d2 = n
		}
	}
	result.Start, result.End, result.Precision = dateWindow(y, m, d)
	if m2 != 0 || d2 != 0 {
		if m2 == 0 {
			m2 = m
		}
		_, result.End, _ = dateWindow(y, m2, d2)
		result.Precision = "range"
		if result.Start > result.End {
			return Date{}
		}
	}
	return result
}

type dateMatch struct {
	start, end int
	value      Date
}

func extractDates(field, text string) []Date {
	switch field {
	case "identifier", "capture_id", "metadata_updated", "access_date", "response_date", "record_url", "updated":
		return nil
	}
	if text == "" {
		return nil
	}
	role := "mention"
	if field == "dates" {
		role = "published_date"
	}
	if !strings.ContainsAny(text, "0123456789") && !centuryCue.MatchString(text) {
		return nil
	}
	var matches []dateMatch
	for _, r := range dateRules {
		for _, p := range r.re.FindAllStringSubmatchIndex(text, -1) {
			start, end := p[0], p[1]
			if r.layout == "decade" && dateJoinStart.MatchString(text[end:]) {
				continue
			}
			if r.layout != "skip" && !dateContext(text, start, end, r.layout) {
				continue
			}
			var parts []string
			for j := 2; j < len(p); j += 2 {
				parts = append(parts, text[p[j]:p[j+1]])
			}
			v := parseDate(r.layout, parts, field)
			v.Field, v.Text, v.Role = field, text[start:end], role
			matches = append(matches, dateMatch{start, end, v})
		}
	}
	slices.SortStableFunc(matches, func(a, b dateMatch) int { return cmp.Or(a.start-b.start, b.end-a.end) })
	var out []Date
	end := 0
	for i := 0; i < len(matches); i++ {
		hit := matches[i]
		if hit.start < end {
			continue
		}
		end = hit.end
		for i+1 < len(matches) && matches[i+1].start < end {
			i++
		}
		if i+1 < len(matches) && dateJoin.MatchString(text[end:matches[i+1].start]) {
			i++
			next := matches[i]
			end = next.end
			if hit.value.Start == "" || next.value.End == "" || hit.value.Start > next.value.End {
				continue
			}
			hit.value.End, hit.value.Precision, hit.value.Text = next.value.End, "range", text[hit.start:end]
		}
		if hit.value.Start != "" {
			out = append(out, hit.value)
		}
	}
	return out
}

// Some repositories repeat a deposit timestamp as a standalone day alongside
// the original work year. Exclude only the matching day, never the stated year.
func extractPublishedDates(values []string) []Date {
	timestamps := map[string]bool{}
	for _, v := range values {
		if x := dateTimestamp.FindStringSubmatch(strings.TrimSpace(v)); x != nil {
			timestamps[x[1]] = true
		}
	}
	var out []Date
	for _, v := range values {
		for _, d := range extractDates("dates", v) {
			if d.Precision == "day" && timestamps[d.Start] {
				continue
			}
			out = append(out, d)
		}
	}
	return out
}
