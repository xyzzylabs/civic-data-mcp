package annualtable

import "errors"

// widePanel shares the long reader's evidence shape. Every declared measure
// occupies its own column in the one record for this year and group.
func widePanel(text string, q Selection, format dialect) (Panel, error) {
	if len(q.Select) == 0 || len(q.Select) > MaxMetrics {
		return Panel{}, errors.New("invalid number of measures")
	}
	for _, s := range q.Select {
		if !validName(s) {
			return Panel{}, errors.New("invalid measure")
		}
	}
	names := append([]string{q.Year, q.Group}, q.Select...)
	out := Panel{SourceSHA256: digest(text), Ignored: []int{}}
	seen := map[pair]bool{}
	err := scan(text, format, names, func(r record) error {
		if seen[r.pair] {
			return errors.New("duplicate year and group")
		}
		seen[r.pair] = true
		row := Row{Year: r.year, Group: r.group}
		loc := r.locate("")
		for j, name := range q.Select {
			v, err := parseCount(r.extra[j])
			if err != nil {
				return err
			}
			cell := loc
			cell.Column = name
			row.Values = append(row.Values, v)
			row.Records = append(row.Records, r.ordinal)
			row.Evidence = append(row.Evidence, &cell)
		}
		out.Rows = append(out.Rows, row)
		return nil
	})
	if err != nil {
		return Panel{}, err
	}
	return out, nil
}
