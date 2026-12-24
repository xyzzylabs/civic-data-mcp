// Package research prepares offline sensor features. It has no calendar or
// scoring inputs. Each hour is indexed by elapsed UTC time since local start.
package research

type Reading struct {
	Capacity  int      `json:"capacity,omitempty"`
	FirstUnix int64    `json:"first_unix,omitempty"`
	LastUnix  int64    `json:"last_unix,omitempty"`
	ID        string   `json:"id"`
	Lat       float64  `json:"lat"`
	Lon       float64  `json:"lon"`
	Eligible  bool     `json:"eligible"`
	Reports   int      `json:"reports"`
	Fresh     int      `json:"fresh"`
	Value     *float64 `json:"value"`
	Flags     []string `json:"flags,omitempty"`
}
type Channel struct {
	Hours         [][]Reading    `json:"-"`
	Rows          int            `json:"rows"`
	IDs           int            `json:"reporting_ids"`
	Occupied      int            `json:"occupied_hours"`
	IDHours       int            `json:"occupied_id_hours"`
	FreshRows     int            `json:"fresh_rows"`
	FreshIDHours  int            `json:"fresh_id_hours"`
	Excluded      map[string]int `json:"excluded"`
	UnknownReason string         `json:"unknown_denominator_reason,omitempty"`
}
