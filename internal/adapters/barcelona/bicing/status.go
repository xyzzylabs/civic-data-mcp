package bicing

import (
	"bytes"
	"cmp"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"io"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const MaxAge = 900
const (
	inService    = 1
	maintenance  = 2
	notInService = 3
	planned      = 4
)

// Observation is the v1 binary record. Negative inventory means unavailable
// data. A zero inventory remains a valid observation.
type Observation struct {
	Updated  uint32
	Reported uint32
	Bikes    int16
	Docks    int16
	State    uint8
	Mismatch bool
}

func (v Observation) Service() string {
	switch v.State {
	case inService:
		return "IN_SERVICE"
	case maintenance:
		return "MAINTENANCE"
	case notInService:
		return "NOT_IN_SERVICE"
	case planned:
		return "PLANNED"
	default:
		return "unknown"
	}
}
func (v Observation) Fresh() bool {
	lag := int64(v.Updated) - int64(v.Reported)
	return v.State == inService && v.Reported != 0 && lag >= 0 && lag <= MaxAge
}

type Quality struct {
	OutOfService     int `json:"not_in_service"`
	MissingReported  int `json:"missing_reported"`
	Future           int `json:"negative_lag"`
	Stale            int `json:"lag_over_900s"`
	MissingBikes     int `json:"missing_bikes"`
	MissingDocks     int `json:"missing_docks"`
	ZeroBikes        int `json:"zero_bikes"`
	Mismatch         int `json:"bike_type_mismatch"`
	NegativeBikes    int `json:"negative_bikes,omitempty"`
	NegativeBikeType int `json:"negative_bike_type,omitempty"`
}

func (q *Quality) Add(x Quality) {
	q.OutOfService += x.OutOfService
	q.MissingReported += x.MissingReported
	q.Future += x.Future
	q.Stale += x.Stale
	q.MissingBikes += x.MissingBikes
	q.MissingDocks += x.MissingDocks
	q.ZeroBikes += x.ZeroBikes
	q.Mismatch += x.Mismatch
	q.NegativeBikes += x.NegativeBikes
	q.NegativeBikeType += x.NegativeBikeType
}

type Status struct {
	Hours   []snapshot.Hour   `json:"hours"`
	Fresh   []snapshot.Hour   `json:"fresh"`
	Quality []Quality         `json:"quality"`
	Series  map[string][]byte `json:"series"`
}

func observation(r []string, t int64, q *Quality) (Observation, error) {
	v := Observation{Updated: uint32(t)}
	switch r[7] {
	case "IN_SERVICE":
		v.State = inService
	case "MAINTENANCE":
		v.State = maintenance
	case "NOT_IN_SERVICE":
		v.State = notInService
	case "PLANNED":
		v.State = planned
	case "NA", "":
	default:
		return v, fail("schema_changed", "unknown station service code")
	}
	if !missing(r[5]) {
		reported, err := strconv.ParseUint(r[5], 10, 32)
		if err != nil {
			return v, fail("schema_changed", "invalid last_reported seconds")
		}
		v.Reported = uint32(reported)
	}
	var values [4]int16
	for i, s := range r[1:5] {
		if missing(s) {
			values[i] = -1
			continue
		}
		num, err := strconv.ParseInt(s, 10, 16)
		if err != nil || s[0] == '+' || (num == 0 && s[0] == '-') {
			return v, fail("schema_changed", "invalid inventory count")
		}
		if num < 0 && i != 0 && i != 2 {
			return v, fail("schema_changed", "negative mechanical bike or dock count")
		}
		values[i] = int16(num)
	}
	v.Bikes, v.Docks = values[0], values[3]
	// Historical exports can include a negative electric-bike component,
	// carried through the publisher's sum. Accept only that consistent
	// pattern. Retain a nonnegative published total, never reconstruct one.
	if !missing(r[3]) && values[2] < 0 {
		if missing(r[1]) || values[1] < 0 || int(v.Bikes) != int(values[1])+int(values[2]) {
			return v, fail("schema_changed", "unexpected negative bike breakdown")
		}
		q.NegativeBikeType++
		if v.Bikes < 0 {
			q.NegativeBikes++
			v.Bikes = -1
		}
	} else if !missing(r[1]) && v.Bikes < 0 {
		return v, fail("schema_changed", "invalid inventory count")
	}
	v.Mismatch = v.Bikes >= 0 && values[1] >= 0 && values[2] >= 0 && int(v.Bikes) != int(values[1])+int(values[2])
	return v, nil
}

func statusIndex(reports map[string][]Observation, m *snapshot.Manifest, start time.Time, quality []Quality) (*Status, error) {
	n := len(quality)
	s := &Status{make([]snapshot.Hour, n), make([]snapshot.Hour, n), quality, make(map[string][]byte)}
	// Separate compressed records by station so as-of reads can decode just
	// one station. Time order and a sorted ID list make the index deterministic.
	var buf bytes.Buffer
	writer := zlib.NewWriter(&buf)
	for _, key := range sortedIDs(reports) {
		series := reports[key]
		slices.SortFunc(series, func(a, b Observation) int { return cmp.Compare(a.Updated, b.Updated) })
		for i, v := range series {
			h := int((int64(v.Updated) - start.Unix()) / 3600)
			q := &s.Quality[h]
			repeated := i > 0 && series[i-1].Updated == v.Updated
			if repeated && series[i-1] != v {
				return nil, fail("ambiguous_edition", "conflicting station records at the same update")
			}
			add(&s.Hours[h], key, repeated)
			if v.Fresh() {
				add(&s.Fresh[h], key, repeated)
			}
			// Freshness reasons form a partition. Inventory diagnostics may overlap.
			switch {
			case v.State != inService:
				q.OutOfService++
			case v.Reported == 0:
				q.MissingReported++
			case v.Reported > v.Updated:
				q.Future++
			case v.Updated-v.Reported > MaxAge:
				q.Stale++
			}
			if v.Bikes < 0 {
				q.MissingBikes++
			}
			if v.Docks < 0 {
				q.MissingDocks++
			}
			if v.Bikes == 0 {
				q.ZeroBikes++
			}
			if v.Mismatch {
				q.Mismatch++
			}
		}
		buf.Reset()
		writer.Reset(&buf)
		if binary.Write(writer, binary.LittleEndian, series) != nil || writer.Close() != nil {
			return nil, fail("storage_error", "cannot encode station observations")
		}
		s.Series[key] = bytes.Clone(buf.Bytes())
		delete(reports, key)
	}
	for _, h := range s.Hours {
		m.Counts.Add(h.Counts)
	}
	return s, nil
}

func sortedIDs[T any](items map[string]T) []string {
	ids := make([]string, 0, len(items))
	for id := range items {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func add(h *snapshot.Hour, id string, duplicate bool) {
	h.Counts.Rows++
	if duplicate {
		h.Counts.DuplicateRows++
	}
	if len(h.IDs) == 0 || h.IDs[len(h.IDs)-1] != id {
		h.IDs = append(h.IDs, id)
	}
}

func DecodeStatus(m snapshot.Manifest, b []byte) (*Status, error) {
	if m.Transform != StatusVersion {
		return nil, fail("unsupported_edition", "expected a Bicing status snapshot")
	}
	start, end, err := snapshot.Month(m.DeclaredMonth, m.Timezone)
	if err != nil {
		return nil, err
	}
	n := int(end.Sub(start) / time.Hour)
	var s Status
	if json.Unmarshal(b, &s) != nil || len(s.Hours) != n || len(s.Fresh) != n || len(s.Quality) != n || m.Excluded == nil {
		return nil, fail("schema_changed", "invalid Bicing index")
	}
	return &s, nil
}

// Latest returns the last update no later than t. The caller reports its
// age separately from the publisher's last_reported lag.
func (s *Status) Latest(id string, t int64) (*Observation, error) {
	data, err := s.records(id)
	if err != nil {
		return nil, err
	}
	idx := sort.Search(data.Len(), func(i int) bool { return data.at(i) > t })
	if idx == 0 {
		return nil, nil
	}
	v := data.get(idx - 1)
	return &v, nil
}

type records []byte

var recordSize = binary.Size(Observation{})

func (d records) Len() int       { return len(d) / recordSize }
func (d records) at(i int) int64 { return int64(binary.LittleEndian.Uint32(d[i*recordSize:])) }
func (d records) get(i int) Observation {
	var v Observation
	// records() verifies the fixed width before a range is selected.
	_, _ = binary.Decode(d[i*recordSize:], binary.LittleEndian, &v)
	return v
}

// Visit walks only the requested elapsed interval of one station.
func (s *Status) Visit(id string, from, until int64, visit func(Observation)) error {
	d, err := s.records(id)
	if err != nil {
		return err
	}
	first := sort.Search(d.Len(), func(i int) bool { return d.at(i) >= from })
	for i := first; i < d.Len() && d.at(i) < until; i++ {
		visit(d.get(i))
	}
	return nil
}
func (s *Status) records(id string) (records, error) {
	encoded, ok := s.Series[id]
	if !ok {
		return nil, nil
	}
	invalid := fail("schema_changed", "invalid station series")
	r, err := zlib.NewReader(bytes.NewReader(encoded))
	if err != nil {
		return nil, invalid
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, int64(maxPerStation*recordSize+1)))
	if err != nil || len(b)%recordSize != 0 {
		return nil, invalid
	}
	return records(b), nil
}
