package resources

import (
	"maps"
	"slices"
)

type Profile struct {
	Status      string   `json:"status"`
	Years       []int    `json:"years"`
	Groups      []string `json:"groups"`
	TotalGroups int      `json:"total_groups"`
	Observed    int      `json:"observed_values"`
	Empty       int      `json:"empty_values"`
}

// Only count actual records for the reviewed measures. A date seen only in
// an unrelated column is not evidence that the requested measure was present.
func (v *inventory) profile(r *Resource) *Profile {
	p := &Profile{Status: "invalid_annual_table", Years: []int{}, Groups: []string{}}
	panel, err := project(r, v.files[r.Capture.SHA])
	if err != nil {
		return p
	}
	years := map[int]bool{}
	groups := map[string]bool{}
	for _, row := range panel.Rows {
		for i, record := range row.Records {
			if record == 0 {
				continue
			}
			years[row.Year] = true
			groups[row.Group] = true
			if row.Values[i] == nil {
				p.Empty++
			} else {
				p.Observed++
			}
		}
	}
	p.Status = "checked"
	p.TotalGroups = len(groups)
	p.Years = slices.Sorted(maps.Keys(years))
	p.Groups = slices.Sorted(maps.Keys(groups))[:min(32, len(groups))]
	return p
}
