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

// Levels retains extrema of the original minute values. Never sum decibels.
type Levels struct {
	Rows int     `json:"rows"`
	Min  float64 `json:"min"`
	Max  float64 `json:"max"`
}

type Hour struct {
	Levels map[string]Levels  `json:"levels,omitempty"`
	LAeq   map[string]float64 `json:"laeq_db,omitempty"`
	Counts Counts             `json:"counts"`
	IDs    []string           `json:"ids"`
}

type Excluded struct {
	MissingFlag        int `json:"missing_flag,omitempty"`
	RejectedFlag       int `json:"rejected_flag,omitempty"`
	OtherVariables     int `json:"other_variables,omitempty"`
	Unkeyed            int `json:"unkeyed"`
	OutsideMonth       int `json:"outside_month"`
	InvalidCoordinates int `json:"invalid_coordinates,omitempty"`
}

// PowerPoint selects a regional NASA POWER series. It is not a station.
type PowerPoint struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// Profile freezes the operator-defined table semantics in this snapshot.
// Native editions have no profile and retain their original manifest encoding.
type Profile struct {
	Power          *PowerPoint       `json:"power_point,omitempty"`
	RequiredValues map[string]string `json:"required_values,omitempty"`

	Edition  string   `json:"edition_year,omitempty"`
	Stations []string `json:"xema_stations,omitempty"`

	City       string              `json:"city"`
	Title      string              `json:"title"`
	Aliases    map[string][]string `json:"aliases,omitempty"`
	Columns    []string            `json:"columns"`
	KeyColumns []string            `json:"key_columns,omitempty"`
	Latitude   string              `json:"latitude,omitempty"`
	Longitude  string              `json:"longitude,omitempty"`
	Label      string              `json:"label,omitempty"`
	Delimiter  string              `json:"delimiter,omitempty"`
	Date       string              `json:"date_column,omitempty"`
}

type Manifest struct {
	Profile          *Profile  `json:"profile,omitempty"`
	Excluded         *Excluded `json:"excluded,omitempty"`
	Publisher        string    `json:"publisher"`
	DatasetID        string    `json:"dataset_id"`
	DistributionID   string    `json:"distribution_id"`
	Input            Pin       `json:"input"`
	FinalURL         string    `json:"final_url"`
	AccessDate       string    `json:"access_date"`
	Rights           string    `json:"rights"`
	Member           string    `json:"member"`
	Bytes            int64     `json:"bytes"`
	CSVBytes         int64     `json:"csv_bytes"`
	Columns          string    `json:"columns"`
	Encoding         string    `json:"encoding"`
	Measurement      string    `json:"measurement"`
	Timezone         string    `json:"timezone"`
	DeclaredMonth    string    `json:"declared_month"`
	ObservedFirstUTC string    `json:"observed_first_utc"`
	ObservedLastUTC  string    `json:"observed_last_utc"`
	Clock            Clock     `json:"clock"`
	Counts           Counts    `json:"counts"`
	Parser           string    `json:"parser"`
	Transform        string    `json:"transform"`
	IndexSchema      string    `json:"index_schema"`
	IndexSHA256      string    `json:"index_sha256"`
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
