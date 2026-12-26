package indicators

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
)

// Only remove words whose meaning is accounted for. Residual terms may be a
// second place, a different population or a condition on the measurement.
type wordSet map[string]bool

func words(s string) wordSet {
	out := wordSet{}
	for _, w := range strings.Fields(s) {
		out[w] = true
	}
	return out
}
func (s wordSet) has(group string) bool {
	for _, w := range strings.Fields(group) {
		if s[w] {
			return true
		}
	}
	return false
}
func hasPhrase(s, q string) bool { return q != "" && strings.Contains(" "+s+" ", " "+q+" ") }
func removePhrase(s, q string) string {
	return strings.TrimSpace(strings.ReplaceAll(" "+s+" ", " "+q+" ", " "))
}

var commonWords = words(`a an and the which what where can you how many much have has are is were was with of for by per in on to show me latest newest most recent available up date current source sources find get data dataset datasets please about reported
a al del de d el la els les las los l que quina quin quins quines cual cuales son es te tiene en per por para i y amb con pel dels des un una mes ultimes ultims ultima ultimo ultimos ultimas recents recientes actual actuals font fonts fuente fuentes datos dades mas reciente buscar busca mostra hay sobre municipi municipio
в во по из с за о об от на и для как какой какая какие где у мне сколько найди найти покажи есть свежие свежий свежая самые последние последний последняя актуальные актуальный источник источники данных данные статистика год году года`)

const (
	powerWords     = "electricity electric electrical power electricitat electrica electrico electricidad electrics электроэнергии электроэнергию электроэнергия электричества электричество электропотребление электропотребления электропотреблении"
	useWords       = "consumption use usage consumed consum consumo gast gasto потребление потребления потреблении потребляют потребляли потребили израсходовано"
	incidents      = "incidents incident incidentes incidente инцидент инциденты инцидентов происшествия происшествий"
	rents          = "rent rental lease leases lloguer lloguers alquiler alquileres аренда аренде аренды аренду"
	contractsWords = "contracts contract agreements leases contractes contracte contratos contrato договоры договоров договора"
	wasteWords     = "waste refuse rubbish garbage residus residuos отходы отходов мусора мусор"
	separateWords  = "separate separately selective sorted selectiva selectiu separada раздельный раздельного раздельно отдельно"
	peopleWords    = "person resident residents capita inhabitant hab habitant habitants habitante habitantes persona жителя житель человека душу"
	dayWords       = "day daily dia diari diario diaria день ежедневно сутки"
	yearWords      = "annual yearly year any ano anual anuals anuales год ежегодно годовой годовых"
	monthWords     = "monthly month mes mensual ежемесячно месяц месяцам помесячно"
	massWords      = "kg kilograms kilogram quilos quilograms kilos kilogramos кг килограмм килограммов"
)

func titleMatches(title, id string) bool {
	if a, ok := aggregates[id]; ok {
		return hasPhrase(title, a.title)
	}
	w := words(title)
	switch id {
	case "consumption", "electricity_consumption":
		return w.has(powerWords) && w.has(useWords)
	case "reported_incidents":
		return w.has(incidents) && w.has("112 cat112")
	case "dwellings":
		return w.has(rents) && w.has("habitatges viviendas dwellings contracts contractes")
	case "mass_per_resident_day", "mass_per_resident_year", "separate_collection_mass_per_resident_year":
		return w.has(wasteWords)
	}
	return false
}

var isoReportingPeriod = regexp.MustCompile(`\b[0-9]{4}-[0-9]{2}\b`)
var reportingYear = regexp.MustCompile(`^[0-9]{4}$`)
var monthNames = []string{
	"january gener enero январь января январе", "february febrer febrero февраль февраля феврале", "march marc marzo март марта марте",
	"april abril апрель апреля апреле", "may maig mayo май мая мае", "june juny junio июнь июня июне", "july juliol julio июль июля июле",
	"august agost agosto август августа августе", "september setembre septiembre сентябрь сентября сентябре", "october octubre октябрь октября октябре",
	"november novembre noviembre ноябрь ноября ноябре", "december desembre diciembre декабрь декабря декабре",
}

func validFindPeriod(v string) bool {
	if v == "all" || v == "latest" {
		return true
	}
	layout := "2006"
	if len(v) > 4 {
		layout = "2006-01"
	}
	d, err := time.Parse(layout, v)
	return err == nil && d.Year() > 0 && d.Format(layout) == v
}

func (o *FoundSource) reportingPeriod() string {
	q := o.Request
	var targets []string
	if q.Period != "" {
		targets = append(targets, q.Period)
	}
	for _, iso := range isoReportingPeriod.FindAllString(q.Question, -1) {
		addReason(&targets, iso)
	}
	text := catalog.Normalize(isoReportingPeriod.ReplaceAllString(q.Question, " "))
	if words(text).has("latest newest ultims ultimes ultima ultimo ultimos ultimas свежие свежий свежая последние последний последняя") {
		addReason(&targets, "latest")
	}
	for _, phrase := range []string{"all years", "all periods", "full history", "tota la serie", "tots els anys", "toda la serie", "todos los anos", "всю историю", "все годы", "весь период"} {
		if hasPhrase(text, phrase) {
			addReason(&targets, "all")
			text = removePhrase(text, phrase)
		}
	}
	var years, months []string
	var rest []string
	for _, word := range strings.Fields(text) {
		if reportingYear.MatchString(word) {
			years = append(years, word)
			continue
		}
		i := slices.IndexFunc(monthNames, func(names string) bool { return hasPhrase(names, word) })
		if i < 0 {
			rest = append(rest, word)
			continue
		}
		months = append(months, fmt.Sprintf("%02d", i+1))
	}
	if len(years) == 1 && len(months) <= 1 {
		stamp := years[0]
		if len(months) > 0 {
			stamp += "-" + months[0]
		}
		addReason(&targets, stamp)
	} else if len(years)+len(months) > 0 {
		addReason(&o.Reasons, "ambiguous_period")
	}
	o.Period = "latest"
	if len(targets) > 1 {
		addReason(&o.Reasons, "conflicting_periods")
	}
	if len(targets) == 1 {
		if validFindPeriod(targets[0]) {
			o.Period = targets[0]
		} else {
			addReason(&o.Reasons, "invalid_period")
		}
	}
	return strings.Join(rest, " ")
}

// Some municipal sources use "Name, l'" and others use "L'Name".
// This equivalence is for discovery alone. Selection uses exact row keys.
func placeKey(s string) string {
	name := catalog.Normalize(s)
	if strings.HasSuffix(name, " l") {
		return "l " + strings.TrimSuffix(name, " l")
	}
	return name
}

func (o *FoundSource) resolvePlace(text string, views []sampleView) string {
	var names []string
	for _, v := range views {
		if v.place != "" {
			addReason(&names, v.place)
		}
	}
	if o.Request.Place != "" {
		o.Place = placeKey(o.Request.Place)
	}
	// Longest match first so that a shorter town name cannot absorb a longer one.
	slices.SortStableFunc(names, func(a, b string) int { return len(b) - len(a) })
	for _, name := range names {
		if hasPhrase(text, name) {
			if o.Place != "" && o.Place != name {
				addReason(&o.Reasons, "multiple_places")
			}
			o.Place = name
			text = removePhrase(text, name)
		}
	}
	if o.Place == "" {
		addReason(&o.Reasons, "municipality_required")
	}
	if o.Place != "" && !slices.Contains(names, o.Place) {
		addReason(&o.Reasons, "municipality_not_observed")
	}
	return text
}

func (o *FoundSource) interpret(views []sampleView) {
	text := o.resolvePlace(o.reportingPeriod(), views)
	recognized := wordSet{}
	var ids []string
	use := func(id string, terms ...string) {
		if id != "" {
			addReason(&ids, id)
		}
		for _, group := range terms {
			for _, term := range strings.Fields(group) {
				recognized[term] = true
			}
		}
	}
	text = aggregateIntent(text, use)
	w := words(text)
	if strings.ContainsAny(o.Request.Question, "%<>≤≥=‰") {
		addReason(&o.Reasons, "unsupported_condition")
	}
	electricity := w.has(powerWords) && (w.has(useWords) || w.has("электропотребление электропотребления электропотреблении"))
	if electricity {
		use("consumption", powerWords, useWords, "energia sector sectors sectores секторам секторов kwh киловатт квт ч", yearWords)
		if w.has(monthWords) {
			addReason(&o.Reasons, "unsupported_grain")
		}
	}
	if w.has(incidents) {
		use("reported_incidents", incidents, monthWords, "cat112 112 cat gestionats gestionados operatius operativos managed operational type types tipus tipo tipos типам зарегистрировано зарегистрированных количество число number count nombre numero")
	}
	rentalContracts := w.has(rents) && w.has(contractsWords)
	if rentalContracts {
		use("dwellings", rents, contractsWords, "registered registrats registrados nombre numero number count количество заключено зарегистрированных зарегистрировано")
	}
	if w.has(wasteWords) || w.has(separateWords) {
		if !w.has(wasteWords) && !w.has("collection recollida recogida сбора сбор") {
			addReason(&o.Reasons, "waste_basis_required")
		}
		id := ""
		switch {
		case !w.has(peopleWords) || w.has(yearWords) == w.has(dayWords):
			addReason(&o.Reasons, "waste_basis_required")
		case w.has(separateWords) && w.has(dayWords):
			addReason(&o.Reasons, "unsupported_grain")
		case w.has(separateWords):
			id = "separate_collection_mass_per_resident_year"
		case w.has(dayWords):
			id = "mass_per_resident_day"
		default:
			id = "mass_per_resident_year"
		}
		use(id, wasteWords, peopleWords, separateWords, dayWords, yearWords, massWords, "municipal municipals municipales муниципальных бытовых одного населения")
		if w.has(separateWords) {
			use("", "collected collection recollida recogida сбора сбор собранных")
		}
	}
	// Broader catalog vocabulary, including field aliases with their units.
	// Prefer complete phrases over a shorter heading embedded inside them.
	if len(ids) == 0 && !w.has(wasteWords) && !w.has(separateWords) {
		fields := strings.Fields(text)
		for start := 0; start < len(fields); start++ {
			for end := min(len(fields), start+8); end > start; end-- {
				phrase := strings.Join(fields[start:end], " ")
				m, ok := fieldTerms[phrase]
				if alias, known := questionAliases[phrase]; known {
					m.ID, m.Role, ok = alias, "measurement", true
				}
				if ok && m.Role == "measurement" {
					use(m.ID, phrase)
					start = end - 1
					break
				}
			}
		}
	}
	if o.Request.Measurement != "" {
		addReason(&ids, o.Request.Measurement)
	}
	switch len(ids) {
	case 0:
		addReason(&o.Reasons, "measurement_required")
	case 1:
		o.Measurement = ids[0]
		// A generic heading alone cannot establish these narrower definitions.
		switch o.Measurement {
		case "dwellings":
			if !rentalContracts {
				addReason(&o.Reasons, "rental_contracts_not_specified")
			}
		case "reported_incidents":
			if !w.has("cat112 112") {
				addReason(&o.Reasons, "incident_service_required")
			}
		case "consumption":
			if !electricity {
				addReason(&o.Reasons, "electricity_not_specified")
			}
		}
	default:
		addReason(&o.Reasons, "multiple_measurements")
	}
	for _, word := range strings.Fields(text) {
		if !recognized[word] && !commonWords[word] {
			addReason(&o.Unresolved, word)
		}
	}
	if len(o.Unresolved) > 0 {
		addReason(&o.Reasons, "unresolved_terms")
	}
}

// Extra natural-language aliases supplement the catalog's field vocabulary.
var questionAliases = map[string]string{
	"население": "population", "населения": "population", "численность населения": "population", "poblacio": "population", "poblacion": "population",
	"осадки": "precipitation", "осадков": "precipitation", "дождь": "precipitation",
	"температура": "temperature", "температура воздуха": "air_temperature", "средняя температура": "mean_temperature", "относительная влажность": "relative_humidity",
}

// Title families broaden metadata suggestions across languages. They never
// choose a measurement, declare a unit, or authorize a numerical comparison.
var subjectAliases = []string{
	"noise sound soroll sorolls ruido шум шума шумовое",
	"bicing bicycles bicycle bikes bicicletes bicicletas велосипеды велосипедов велопрокат",
	"traffic transit trafic trafico трафик трафика движение движения",
	"air aire воздуха воздух",
	"weather meteorologia meteorologiques метео погода погоды",
	"rain rainfall precipitation precipitacio precipitacions precipitacion pluja lluvia дождь осадки осадков",
	"population poblacio poblacion население населения",
	"water agua aigua воды вода",
	"temperature temperatura температура температуры",
	wasteWords, rents, incidents,
}

func subjects(text string) []string {
	w := words(text)
	var result []string
	for _, family := range subjectAliases {
		if w.has(family) {
			result = append(result, family)
		}
	}
	return result
}
