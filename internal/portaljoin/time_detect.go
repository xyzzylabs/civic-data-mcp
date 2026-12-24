package portaljoin

import (
	"sort"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
)

// Recognize semantic names before looking at values. Four-digit IDs,
// postal codes and day-of-week labels are not years or observation dates.
func timeRole(field Field) string {
	name := catalog.Normalize(field.Name)
	// Bulk Socrata catalogues use display types such as "Calendar date".
	typ := strings.ReplaceAll(strings.ToLower(field.Type), " ", "_")
	if strings.HasSuffix(name, " label") || strings.HasSuffix(name, " status") {
		return ""
	}
	switch name {
	case "any", "ano", "year", "yyyy", "exercici", "ejercicio", "any referencia", "ano referencia", "reference year", "any exercici", "any calendari", "any edicio", "any edici", "campanya":
		return "year"
	case "mes", "month", "num mes", "numero mes":
		return "month"
	case "dia", "day", "dia mes", "day of month":
		if typ == "calendar_date" || typ == "date" {
			return "date"
		}
		return "day"
	case "hora", "hour", "time", "clock":
		return "clock"
	case "per ode", "period", "periode", "periodo", "yearmonth", "year month", "any mes", "ano mes", "yyyymm":
		return "period"
	case "timestamp", "instant", "datetime", "date time", "data hora", "data i hora", "fecha hora", "datahora", "observed at", "measured at", "event time", "event timestamp", "timestamp utc", "created at", "updated at", "modified at", "published at", "last update":
		return "datetime"
	case "datacreacio", "datageneracio", "dataactualitzacio", "data", "fecha", "date", "day date", "observation date", "event date", "start date", "end date", "published", "updated", "created", "modified":
		return "date"
	}
	if strings.HasPrefix(name, "datahora") || strings.HasPrefix(name, "data hora ") {
		return "datetime"
	}
	for _, word := range strings.Fields(name) {
		switch word {
		case "date", "data", "fecha", "timestamp", "datetime":
			return "date"
		}
	}
	switch typ {
	case "date", "timestamp", "timestamptz", "calendar_date", "floating_timestamp", "fixed_timestamp", "datetime":
		return "date"
	}
	return ""
}

func timeMetadata(name string) bool {
	name = catalog.Normalize(name)
	for _, key := range []string{"actualitz", "actualiz", "publicaci", "data pub", "datapub", "creacio", "generacio", "published", "edited", "created", "creation", "modifi", "update", "ingest", "extract", "download", "carga", "carrega", "refresh", "metadata"} {
		if strings.Contains(name, key) {
			return true
		}
	}
	return false
}

func timeCandidates(rows []Row, fields []Field, loc *time.Location) []Candidate {
	// Use only projected fields. Include keys with null values so unavailable
	// columns can be distinguished from absent columns.
	projected := map[string]Field{}
	for _, row := range rows {
		for key := range row {
			projected[key] = Field{Name: key}
		}
	}
	for _, f := range fields {
		projected[f.Name] = f
	}
	var keys []string
	for key := range projected {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	roles := map[string][]string{}
	for _, key := range keys {
		role := timeRole(projected[key])
		if role != "" {
			roles[role] = append(roles[role], key)
		}
	}
	var out []Candidate
	add := func(names []string, role string) {
		c := Candidate{Fields: names}
		precision := map[string]int{"year": 1, "month": 2, "day": 3, "hour": 4}
		hasFloating, hasSlash, onlyMidnight := false, false, true
		for _, row := range rows {
			v, why := timeRow(row, names)
			if why != "" {
				continue
			}
			if strings.Contains(timeText(row[names[0]]), "/") {
				hasSlash = true
			}
			if c.Kind == "" || precision[c.Kind] > precision[v.grain] {
				c.Kind = v.grain
			}
			if v.grain == "hour" {
				hasFloating = hasFloating || !v.offset
				if v.offset || !v.t.Equal(v.t.Truncate(24*time.Hour)) {
					onlyMidnight = false
				}
			}
		}
		if c.Kind == "" {
			switch role {
			case "year":
				c.Kind = "year"
			case "month", "period":
				c.Kind = "month"
			case "datetime", "clock":
				c.Kind = "hour"
			default:
				c.Kind = "day"
			}
		}
		var notes []string
		if catalog.Normalize(names[0]) == "campanya" {
			c.ExplicitOnly = true
			notes = append(notes, "Confirm the campaign uses a single calendar year.")
		}
		if (c.Kind == "day" || c.Kind == "hour") && len(names) == 1 && onlyMidnight && hasFloating && (role == "date" || role == "period") {
			c.Kind = "day"
			hasFloating = false
			notes = append(notes, "Midnight-only floating dates are day labels.")
		}
		for _, name := range names {
			if timeMetadata(name) || timeMetadata(projected[name].Label) {
				c.ExplicitOnly = true
				notes = append(notes, "A publication or update field needs explicit selection.")
				break
			}
		}
		if hasSlash {
			c.ExplicitOnly = true
			notes = append(notes, "Slash dates assume day/month/year.")
		}
		if hasFloating {
			c.ExplicitOnly = true
			notes = append(notes, "Unzoned times assume "+loc.String()+". Missing and repeated wall hours are excluded.")
		}
		c.Note = strings.Join(notes, " ")
		out = append(out, c)
	}
	// Compose a single unambiguous series of calendar components. If there are
	// multiple dates, leave them separate for explicit selection.
	for _, k := range keys {
		role := timeRole(projected[k])
		switch role {
		case "year":
			names := []string{k}
			if len(roles["year"]) == 1 && len(roles["month"]) == 1 {
				names = append(names, roles["month"][0])
				role = "month"
				if len(roles["day"]) == 1 {
					names = append(names, roles["day"][0])
					role = "day"
					if len(roles["clock"]) == 1 {
						names = append(names, roles["clock"][0])
						role = "clock"
					}
				}
			}
			add(names, role)
		case "date":
			names := []string{k}
			if len(roles["date"]) == 1 && len(roles["clock"]) == 1 {
				names = append(names, roles["clock"][0])
				role = "clock"
			}
			add(names, role)
		case "month", "day", "clock":
			// A component alone is not a period. Accept a full date/datetime
			// stored under day/time, or a full YYYY-MM under month.
			for _, row := range rows {
				v, why := timeRow(row, []string{k})
				if why == "" && v.grain != "year" && (role != "clock" || v.grain == "hour") {
					add([]string{k}, role)
					break
				}
			}
		case "datetime", "period":
			add([]string{k}, role)
		}
	}
	return out
}
