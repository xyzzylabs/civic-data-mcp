package observations

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type HistoryRequest struct {
	SnapshotID string `json:"snapshot_id" jsonschema:"Bicing information snapshot"`
	StatusID   string `json:"status_snapshot_id,omitempty" jsonschema:"Optional Bicing status snapshot for the same month"`
	StationID  string `json:"station_id,omitempty" jsonschema:"Filter runs by numeric station ID"`
	At         string `json:"at,omitempty" jsonschema:"Optional RFC3339 instant with station_id for the latest observed position and inventory"`
	Limit      int    `json:"limit,omitempty"`
	Cursor     string `json:"cursor,omitempty"`
}

type Position struct {
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	Observed string  `json:"observed_utc"`
}
type Inventory struct {
	Updated  string  `json:"updated_utc"`
	Reported *string `json:"reported_utc"`
	Bikes    *int    `json:"bikes"`
	Docks    *int    `json:"docks"`
	Service  string  `json:"service"`
	Fresh    bool    `json:"fresh_at_update"`
	Mismatch bool    `json:"bike_type_mismatch"`
}
type LocationRun struct {
	StationID string  `json:"station_id"`
	First     string  `json:"first_observed_utc"`
	Last      string  `json:"last_observed_utc"`
	Samples   int     `json:"samples"`
	Lat       float64 `json:"lat"`
	Lon       float64 `json:"lon"`
	Distance  float64 `json:"meters_from_first"`
}

type History struct {
	Version          string         `json:"version"`
	Request          HistoryRequest `json:"request"`
	EvidenceID       string         `json:"evidence_id"`
	Month            string         `json:"month"`
	LocationIDs      int            `json:"location_ids"`
	MatchedIDs       *int           `json:"matched_ids"`
	StatusOnly       *int           `json:"status_only_ids"`
	MetadataOnly     *int           `json:"metadata_only_ids"`
	Moved            int            `json:"moved_over_25m"`
	MovedIDs         []string       `json:"moved_station_ids"`
	Stable           *int           `json:"stable_ids"`
	StableHours      *int           `json:"stable_id_hours"`
	StableFreshHours *int           `json:"stable_fresh_id_hours"`
	Rule             string         `json:"movement_rule"`
	Warnings         []string       `json:"warnings"`
	Runs             []LocationRun  `json:"runs"`
	Next             string         `json:"next_cursor"`
	Position         *Position      `json:"position"`
	State            *Inventory     `json:"state"`
}

func utc(t int64) string { return time.Unix(t, 0).UTC().Format(time.RFC3339) }
func number(n int16) *int {
	if n < 0 {
		return nil
	}
	v := int(n)
	return &v
}

func GetHistory(ctx context.Context, root string, q HistoryRequest) (History, error) {
	if err := ctx.Err(); err != nil {
		return History{}, err
	}
	r, err := historyReceipt(root, q)
	if err != nil {
		return History{}, err
	}
	if err := ctx.Err(); err != nil {
		return History{}, err
	}
	return *r.History, nil
}

func historyReceipt(root string, q HistoryRequest) (Receipt, error) {
	if q.Limit == 0 {
		q.Limit = 10
	}
	if q.Limit < 1 || q.Limit > 20 {
		return Receipt{}, fail("invalid_request", "limit must be 1 to 20")
	}
	if q.StationID != "" {
		id, err := strconv.ParseUint(q.StationID, 10, 32)
		if err != nil || strconv.FormatUint(id, 10) != q.StationID {
			return Receipt{}, fail("invalid_request", "expected numeric station_id")
		}
	}
	m, data, err := snapshot.LoadIndex(root, q.SnapshotID)
	if err != nil {
		return Receipt{}, err
	}
	l, err := bicing.DecodeLocations(m, data)
	if err != nil {
		return Receipt{}, err
	}
	var status *bicing.Status
	var statusSource *snapshot.Manifest
	if q.StatusID != "" {
		sm, b, err := snapshot.LoadIndex(root, q.StatusID)
		if err != nil {
			return Receipt{}, err
		}
		if sm.DeclaredMonth != m.DeclaredMonth || sm.Timezone != m.Timezone || sm.Input.Synthetic != m.Input.Synthetic {
			return Receipt{}, fail("incompatible_snapshots", "expected compatible Bicing snapshots for the same month")
		}
		status, err = bicing.DecodeStatus(sm, b)
		if err != nil {
			return Receipt{}, err
		}
		statusSource = &sm
	}
	h := History{Version: "get_station_history/v1", Request: q, Month: m.DeclaredMonth, LocationIDs: len(l.Stations), MovedIDs: []string{}, Runs: []LocationRun{},
		Rule:     "Over 25 m from first plausible position in the month using local equirectangular distance (Earth radius 6371000 m). With status, restrict movement counts to matched IDs.",
		Warnings: []string{"Monthly totals cover all stations, including when station_id or at is set. Runs record observations, not exact relocation times."},
	}
	if m.Input.Synthetic {
		h.Warnings = append(h.Warnings, "Synthetic fixture. No publisher measurements.")
	}
	ids := make([]string, 0, len(l.Stations))
	for id := range l.Stations {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	h.summary(ids, l, status)
	if q.At != "" {
		if err := h.asOf(m, l, status); err != nil {
			return Receipt{}, err
		}
	} else if err := h.page(ids, l); err != nil {
		return Receipt{}, err
	}
	raw, err := json.Marshal(h)
	if err != nil {
		return Receipt{}, fail("schema_changed", "invalid station history")
	}
	digest := snapshot.Hash(raw)
	request, _ := json.Marshal(h.Request)
	h.EvidenceID = "loc1." + base64.RawURLEncoding.EncodeToString(request) + "." + digest
	return Receipt{Version: "get_evidence/v1", SnapshotID: q.SnapshotID, EvidenceID: h.EvidenceID, Source: m, StatusSource: statusSource, ResultSHA256: digest, History: &h}, nil
}

func (h *History) summary(ids []string, l *bicing.Locations, s *bicing.Status) {
	stable := map[string]bool{}
	matched := 0
	for _, id := range ids {
		if s != nil && s.Series[id] == nil {
			continue
		}
		matched++
		stable[id] = true
		runs := l.Stations[id]
		for _, run := range runs {
			if run.Distance(runs[0]) > 25 {
				h.MovedIDs = append(h.MovedIDs, id)
				delete(stable, id)
				break
			}
		}
	}
	h.Moved = len(h.MovedIDs)
	if s == nil {
		return
	}
	count := func(hours []snapshot.Hour) *int {
		n := 0
		for _, hour := range hours {
			for _, id := range hour.IDs {
				if stable[id] {
					n++
				}
			}
		}
		return &n
	}
	n, only, meta := len(stable), len(s.Series)-matched, len(ids)-matched
	h.MatchedIDs, h.Stable, h.StatusOnly, h.MetadataOnly = &matched, &n, &only, &meta
	h.StableHours, h.StableFreshHours = count(s.Hours), count(s.Fresh)
	h.Warnings = append(h.Warnings, "Stable counts exclude unmatched and moved IDs. They do not require a contemporaneous position for every hour.")
}

func (h *History) page(ids []string, l *bicing.Locations) error {
	q := h.Request
	cursor := q.Cursor
	q.Cursor = ""
	raw, _ := json.Marshal(q)
	token := func(i int) string {
		return fmt.Sprintf("%d.%s", i, snapshot.Hash(fmt.Appendf(raw, "/%d", i)))
	}
	offset := 0
	if cursor != "" {
		prefix, _, _ := strings.Cut(cursor, ".")
		n, err := strconv.Atoi(prefix)
		if err != nil || n <= 0 || n%q.Limit != 0 || cursor != token(n) {
			return fail("invalid_request", "invalid history cursor")
		}
		offset = n
	}
	pos := 0
	for _, id := range ids {
		if q.StationID != "" && id != q.StationID {
			continue
		}
		runs := l.Stations[id]
		for _, run := range runs {
			if len(h.Runs) == q.Limit {
				h.Next = token(pos)
				return nil
			}
			if pos >= offset {
				h.Runs = append(h.Runs, LocationRun{id, utc(l.Ticks[run.First]), utc(l.Ticks[run.Last]), run.Last - run.First + 1, run.Lat, run.Lon, run.Distance(runs[0])})
			}
			pos++
		}
	}
	if offset != 0 && len(h.Runs) == 0 {
		return fail("invalid_request", "history cursor out of range")
	}
	return nil
}

var instant = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

func (h *History) asOf(m snapshot.Manifest, l *bicing.Locations, s *bicing.Status) error {
	q := h.Request
	t, err := time.Parse(time.RFC3339, q.At)
	if err != nil || q.StationID == "" || q.Cursor != "" || !instant.MatchString(q.At) {
		return fail("invalid_request", "at requires a station_id and a second-resolution RFC3339 instant without cursor")
	}
	start, end, err := snapshot.Month(m.DeclaredMonth, m.Timezone)
	if err != nil {
		return err
	}
	if t.Before(start) || !t.Before(end) {
		return fail("outside_coverage", "instant outside the pinned month")
	}
	h.Request.At = utc(t.Unix())
	if p, when, ok := l.At(q.StationID, t.Unix()); ok {
		h.Position = &Position{p.Lat, p.Lon, utc(when)}
	} else {
		h.Warnings = append(h.Warnings, "No plausible position at the last metadata update within 900 seconds.")
	}
	if s == nil {
		return nil
	}
	v, err := s.Latest(q.StationID, t.Unix())
	if err != nil {
		return err
	}
	if v == nil || t.Unix()-int64(v.Updated) > bicing.MaxAge {
		h.Warnings = append(h.Warnings, "No preceding station update within 900 seconds.")
		return nil
	}
	state := &Inventory{Updated: utc(int64(v.Updated)), Bikes: number(v.Bikes), Docks: number(v.Docks), Fresh: v.Fresh(), Service: v.Service(), Mismatch: v.Mismatch}
	if v.Reported != 0 {
		stamp := utc(int64(v.Reported))
		state.Reported = &stamp
	}
	h.State = state
	h.Warnings = append(h.Warnings, "Inventory and position have independent observation times. Bikes and docks are reported counts, not trips.")
	return nil
}

func historyEvidence(root, id string) (Receipt, error) {
	encoded, digest, ok := strings.Cut(strings.TrimPrefix(id, "loc1."), ".")
	b, err := base64.RawURLEncoding.DecodeString(encoded)
	var q HistoryRequest
	invalid := fail("evidence_unavailable", "invalid or unknown history receipt")
	if !ok || !snapshot.DigestPattern.MatchString(digest) || err != nil || json.Unmarshal(b, &q) != nil {
		return Receipt{}, invalid
	}
	r, err := historyReceipt(root, q)
	if err != nil {
		return Receipt{}, err
	}
	if id != r.EvidenceID {
		return Receipt{}, invalid
	}
	return r, nil
}
