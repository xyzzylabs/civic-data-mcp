package portals

import (
	"encoding/json"
	"time"
)

var reeTables = []nationalTable{
	{"dem1", "Evolución de la demanda eléctrica", "demanda/evolucion"},
	{"gen1", "Generación eléctrica por tecnología", "generacion/estructura-generacion"},
	{"gen2", "Evolución de la generación renovable/no renovable", "generacion/evolucion-renovable-no-renovable"},
	{"gen3", "Generación por tecnología renovable", "generacion/estructura-renovables"},
	{"bal1", "Balance de energía eléctrica", "balance/balance-electrico"},
}

type reeItem struct {
	ID, GroupID string
	Attributes  struct {
		Title   string
		Content []reeItem
		Values  []struct {
			Datetime          string
			Value, Percentage json.RawMessage
		}
	}
}

func reeRows(b []byte, t nationalTable, year int) ([]map[string]any, error) {
	var doc struct {
		Data     reeItem
		Included []reeItem
	}
	bad := fail("schema_changed", "invalid REData widget, series or monthly observation")
	if json.Unmarshal(b, &doc) != nil || doc.Data.ID != t.id || doc.Data.Attributes.Title == "" || len(doc.Included) == 0 {
		return nil, bad
	}
	// Balance reports indicators within groups. Do not mix widget-level
	// summary attributes into monthly observations.
	series := doc.Included
	if t.id == "bal1" {
		series = nil
		for _, group := range doc.Included {
			if group.ID == "" || len(group.Attributes.Content) == 0 || len(group.Attributes.Values) > 0 {
				return nil, bad
			}
			for _, s := range group.Attributes.Content {
				if s.GroupID != group.ID {
					return nil, bad
				}
				series = append(series, s)
			}
		}
	}
	if len(series) > 800 {
		return nil, fail("budget_exceeded", "REData window exceeds 800 series")
	}
	var rows []map[string]any
	seen := map[[2]string]bool{}
	for _, s := range series {
		key := [2]string{s.GroupID, s.ID}
		if s.ID == "" || seen[key] || s.Attributes.Title == "" || s.Attributes.Content != nil || s.Attributes.Values == nil || len(s.Attributes.Values) > 12 {
			return nil, bad
		}
		seen[key] = true
		months := map[time.Month]bool{}
		for _, obs := range s.Attributes.Values {
			at, err := time.Parse(time.RFC3339, obs.Datetime)
			v, ok := publishedNumber(obs.Value)
			p, hasPercentage := publishedNumber(obs.Percentage)
			if err != nil || !ok || !hasPercentage || at.Year() != year || at.Day() != 1 || months[at.Month()] {
				return nil, bad
			}
			months[at.Month()] = true
			rows = append(rows, map[string]any{
				"ccaa": "09", "territory": "Catalunya", "ree_geo_id": "9", "series_id": s.ID, "series": s.Attributes.Title,
				"date": at.Format(time.DateOnly), "timestamp": obs.Datetime, "year": year,
				"group_id": s.GroupID, "value": v, "percentage": p,
			})
		}
	}
	return rows, nil
}
