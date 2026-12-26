// Package permission tracks private, operator-reviewed archive correspondence.
// The ledger records claims. It never authenticates the issuer or sends a request.
package permission

import "github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"

const (
	maxDoc   = 8 << 20
	maxImage = 16 << 20
	note     = "Local operator assertions only. Check issuer authority, scope, credit and remaining terms. This is not a public license. No correspondence is sent."
)

func fail(code, detail string) error { return &snapshot.Error{Code: code, Message: detail} }

// Use is the proposed use of a single still in one named project.
// Explicit enums prevent an omitted boolean from silently selecting a scope.
type Use struct {
	Project     string   `json:"project"`
	Channel     string   `json:"channel" jsonschema:"One channel such as online, screening, broadcast or print."`
	Territory   string   `json:"territory" jsonschema:"A two-letter country code or worldwide."`
	Commercial  string   `json:"commercial" jsonschema:"commercial or noncommercial."`
	Edits       []string `json:"edits" jsonschema:"List each change or specify unchanged alone."`
	Appearances int      `json:"appearances" jsonschema:"Total planned appearances in the project."`
	Release     string   `json:"release_on" jsonschema:"Intended use date, YYYY-MM-DD. Present validity is checked separately."`
}
type Grant struct {
	Reference      string   `json:"reference"`
	Title          string   `json:"title"`
	Credit         string   `json:"credit"`
	Conditions     string   `json:"conditions"`
	Channels       []string `json:"channels"`
	Territories    []string `json:"territories"`
	Commercial     string   `json:"commercial"`
	Edits          []string `json:"edits"`
	MaxAppearances int      `json:"max_appearances"`
	From           string   `json:"valid_from"`
	Until          string   `json:"valid_until"`
	Reviewed       bool     `json:"operator_verified"`
	LocalCopy      bool     `json:"local_package_allowed"`
}
type Entry struct {
	CaseID      string   `json:"case_id"`
	PreviousID  string   `json:"previous_id,omitempty"`
	Archive     string   `json:"archive"`
	Key         string   `json:"key"`
	Project     string   `json:"project"`
	OriginalID  string   `json:"original_capture_id,omitempty"`
	References  []string `json:"references"`
	Status      string   `json:"status"`
	Date        string   `json:"document_date"`
	DocumentSHA string   `json:"document_sha256"`
	Grant       *Grant   `json:"grant,omitempty"`
	ImageSHA    string   `json:"image_sha256,omitempty"`
}
type Record struct {
	ID string `json:"permission_id"`
	Entry
}
type Check struct {
	ID  string `json:"permission_id"`
	Use *Use   `json:"use,omitempty" jsonschema:"If omitted, report the record without matching a use."`
}
type Decision struct {
	Record      Record   `json:"record"`
	Latest      string   `json:"latest_id"`
	State       string   `json:"effective_status"`
	Date        string   `json:"checked_on"`
	Matches     bool     `json:"scope_matches"`
	Packageable bool     `json:"packageable"`
	Reasons     []string `json:"reasons"`
	Note        string   `json:"note"`
}
type Selection struct {
	Key string `json:"key"`
	ID  string `json:"permission_id"`
	Use Use    `json:"use"`
}
