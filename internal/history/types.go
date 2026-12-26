// Package history extracts historical references from verified archive
// descriptions. Mentions are evidence of wording, not observation locations.
package history

type Date struct {
	Field     string `json:"field"`
	Text      string `json:"text"`
	Start     string `json:"start"`
	End       string `json:"end"`
	Precision string `json:"precision"`
	Role      string `json:"role"`
}

type Entity struct {
	Period     *Period `json:"period,omitempty"`
	Kind       string  `json:"kind"`
	Field      string  `json:"field"`
	Text       string  `json:"text"`
	Name       string  `json:"name"`
	Code       string  `json:"code,omitempty"`
	Role       string  `json:"role"`
	Basis      string  `json:"basis"`
	URL        string  `json:"url,omitempty"`
	AccessDate string  `json:"access_date,omitempty"`
}
type Municipality struct {
	Name string `json:"municipi"`
	Code string `json:"codi_municipi_ine"`
}
