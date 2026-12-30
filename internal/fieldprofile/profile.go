// Package fieldprofile describes a bounded sample without exposing cell values.
package fieldprofile

import (
	"encoding/json"
	"slices"
	"strings"
)

// Types counts nonempty JSON values. DeclaredType is separate because a
// publisher can declare a numeric field and still transmit strings.
type Field struct {
	Name            string         `json:"name"`
	DeclaredType    string         `json:"declared_type,omitempty"`
	Nonempty        int            `json:"nonempty"`
	Empty           int            `json:"empty"`
	Missing         int            `json:"missing"`
	PossibleMarkers int            `json:"possible_markers"`
	Types           map[string]int `json:"types"`
}

// Counts adds fields per sample, without merging similarly named columns.
type Counts struct {
	Rows            int            `json:"rows"`
	EmptyRows       int            `json:"empty_rows"`
	FieldCount      int            `json:"field_count"`
	NonemptyFields  int            `json:"nonempty_fields"`
	NonemptyCells   int            `json:"nonempty_cells"`
	EmptyCells      int            `json:"empty_cells"`
	MissingCells    int            `json:"missing_cells"`
	PossibleMarkers int            `json:"possible_markers"`
	MarkerFields    int            `json:"marker_fields"`
	Types           map[string]int `json:"types"`
	DeclaredTypes   map[string]int `json:"declared_types,omitempty"`
}

type Summary struct {
	Counts
	Fields []Field `json:"fields"`
}

func (c *Counts) Add(other Counts) {
	c.Rows += other.Rows
	c.EmptyRows += other.EmptyRows
	c.FieldCount += other.FieldCount
	c.NonemptyFields += other.NonemptyFields
	c.NonemptyCells += other.NonemptyCells
	c.EmptyCells += other.EmptyCells
	c.MissingCells += other.MissingCells
	c.PossibleMarkers += other.PossibleMarkers
	c.MarkerFields += other.MarkerFields
	if c.Types == nil {
		c.Types = map[string]int{}
	}
	if c.DeclaredTypes == nil {
		c.DeclaredTypes = map[string]int{}
	}
	for k, n := range other.Types {
		c.Types[k] += n
	}
	for k, n := range other.DeclaredTypes {
		c.DeclaredTypes[k] += n
	}
}

// SetDeclaredTypes attaches publisher metadata for observed field names only.
func (s *Summary) SetDeclaredTypes(types map[string]string) {
	s.DeclaredTypes = map[string]int{}
	for i := range s.Fields {
		f := &s.Fields[i]
		f.DeclaredType = types[f.Name]
		if f.DeclaredType != "" {
			s.DeclaredTypes[f.DeclaredType]++
		}
	}
}

// Profile keeps exact field names except for the two CKAN technical keys.
// Absent keys, present nulls/blank strings and nonempty values are disjoint.
// Marker strings are a flagged subset of nonempty text. No meaning is inferred.
func Profile(rows []map[string]any) Summary {
	s := Summary{Counts: Counts{Rows: len(rows), Types: map[string]int{}}, Fields: []Field{}}
	fields := map[string]*Field{}
	for _, row := range rows {
		empty := true
		for k, v := range row {
			if k == "_id" || k == "_full_text" {
				continue
			}
			f := fields[k]
			if f == nil {
				f = &Field{Name: k, Types: map[string]int{}, Missing: len(rows)}
				fields[k] = f
			}
			f.Missing--
			kind, marker := classify(v)
			if kind == "" {
				f.Empty++
				s.EmptyCells++
				continue
			}
			empty = false
			f.Nonempty++
			s.NonemptyCells++
			f.Types[kind]++
			s.Types[kind]++
			if marker {
				f.PossibleMarkers++
				s.PossibleMarkers++
			}
		}
		if empty {
			s.EmptyRows++
		}
	}
	s.FieldCount = len(fields)
	for _, f := range fields {
		if f.Nonempty > 0 {
			s.NonemptyFields++
		}
		if f.PossibleMarkers > 0 {
			s.MarkerFields++
		}
		s.MissingCells += f.Missing
		s.Fields = append(s.Fields, *f)
	}
	slices.SortFunc(s.Fields, func(a, b Field) int { return strings.Compare(a.Name, b.Name) })
	return s
}

func classify(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "", false
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "":
			return "", false
		case ".", "..", "...", ":", "-", "n/a", "na", "null", "nd", "n.d.", "n/d", "—", "–":
			return "string", true
		}
		return "string", false
	case bool:
		return "boolean", false
	case json.Number, float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return "number", false
	case []any:
		return "array", false
	case map[string]any:
		return "object", false
	default:
		return "other", false
	}
}
