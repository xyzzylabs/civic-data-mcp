// Package snapshot stores verified archives and their hourly presence indexes.
package snapshot

import (
	"time"
	_ "time/tzdata"
)

type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string        { return e.Code + ": " + e.Message }
func fail(code, message string) error { return &Error{code, message} }

type Pin struct {
	Synthetic bool   `json:"synthetic,omitempty"`
	File      string `json:"file"`
	URL       string `json:"url"`
	Catalogue string `json:"catalogue"`
	SHA256    string `json:"sha256"`
}

type Clock struct {
	Total           int `json:"total"`
	LocalZRows      int `json:"local_z_rows"`
	LocalZIDs       int `json:"local_z_ids"`
	UnequalInstants int `json:"unequal_instants"`
}

type Counts struct {
	Rows          int `json:"rows"`
	MissingID     int `json:"missing_id"`
	MissingValue  int `json:"missing_value"`
	InvalidValue  int `json:"invalid_value"`
	DuplicateRows int `json:"duplicate_rows"`
}

func (c *Counts) Add(v Counts) {
	c.Rows += v.Rows
	c.MissingID += v.MissingID
	c.MissingValue += v.MissingValue
	c.InvalidValue += v.InvalidValue
	c.DuplicateRows += v.DuplicateRows
}

func (c Counts) Total() int { return c.Rows + c.MissingID + c.MissingValue + c.InvalidValue }

type Hour struct {
	Counts Counts   `json:"counts"`
	IDs    []string `json:"ids"`
}

type Manifest struct {
	Publisher        string `json:"publisher"`
	DatasetID        string `json:"dataset_id"`
	DistributionID   string `json:"distribution_id"`
	Input            Pin    `json:"input"`
	FinalURL         string `json:"final_url"`
	AccessDate       string `json:"access_date"`
	Rights           string `json:"rights"`
	Member           string `json:"member"`
	Bytes            int64  `json:"bytes"`
	CSVBytes         int64  `json:"csv_bytes"`
	Columns          string `json:"columns"`
	Encoding         string `json:"encoding"`
	Measurement      string `json:"measurement"`
	Timezone         string `json:"timezone"`
	DeclaredMonth    string `json:"declared_month"`
	ObservedFirstUTC string `json:"observed_first_utc"`
	ObservedLastUTC  string `json:"observed_last_utc"`
	Clock            Clock  `json:"clock"`
	Counts           Counts `json:"counts"`
	Parser           string `json:"parser"`
	Transform        string `json:"transform"`
	IndexSchema      string `json:"index_schema"`
	IndexSHA256      string `json:"index_sha256"`
}

type Snapshot struct {
	ID     string   `json:"snapshot_id"`
	Source Manifest `json:"source"`
}

func Month(month, zone string) (time.Time, time.Time, error) {
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return time.Time{}, time.Time{}, fail("timezone_unavailable", "unknown source timezone")
	}
	start, err := time.ParseInLocation("2006-01", month, loc)
	if err != nil || start.Year() < 2000 || start.Year() > 2099 {
		return time.Time{}, time.Time{}, fail("unsupported_edition", "expected a monthly edition YYYY-MM in 2000-2099")
	}
	return start, start.AddDate(0, 1, 0), nil
}
