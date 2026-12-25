package indicators

// Measure describes the evidence available for a field or a derived measure.
// Empty strings retain missing metadata rather than guessing a unit or grain.
type Measure struct {
	ID       string `json:"id"`
	Label    string `json:"label,omitempty"`
	Field    string `json:"field,omitempty"`
	Unit     string `json:"unit,omitempty"`
	Grain    string `json:"grain,omitempty"`
	Method   string `json:"method,omitempty"`
	Universe string `json:"universe,omitempty"`
	Quality  string `json:"quality,omitempty"`
	Role     string `json:"role"`
	Basis    string `json:"basis"`
}
