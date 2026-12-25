// Package fieldreview defines the field constraints shared by source
// adapters and calendar planners. The original profile remains immutable.
package fieldreview

import "slices"

// Review records exceptions to automatic coverage planning. RejectDates are
// calendar days to exclude before rolling up periods, even for annual plans.
type Review struct {
	SuspectDates []string `json:"suspect_dates,omitempty"`
	TimeFields   []string `json:"time_fields,omitempty"`
	Manual       bool     `json:"manual,omitempty"`
	Cautions     []string `json:"cautions,omitempty"`
	RejectDates  []string `json:"reject_dates,omitempty"`
}

func New(fields []string) Review {
	return Review{TimeFields: slices.Clone(fields)}
}

func (r *Review) Warn(note string) {
	r.Cautions = append(r.Cautions, note)
}
