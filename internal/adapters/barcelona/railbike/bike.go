// Package railbike reads operator-pinned GBFS 3.0 Bicing snapshots offline.
package railbike

import (
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

const (
	folder     = "rail-bikes"
	maxSource  = 4 << 20
	maxCapture = 12 << 20
	freshness  = 15 * time.Minute
)

type Receipt struct {
	ID        string `json:"bike_snapshot_id"`
	InfoSHA   string `json:"information_sha256"`
	StatusSHA string `json:"status_sha256"`
	InfoAt    string `json:"info_at"`
	StatusAt  string `json:"status_at"`
	Stations  int    `json:"stations"`
	Statuses  int    `json:"statuses"`
	Unlocated int    `json:"unlocated_statuses"`
}

type Nearby struct {
	Published bool `json:"published"`
	Within    int  `json:"within_radius"`
	Stations  int  `json:"stations"`
	Bikes     int  `json:"bikes"`
	Docks     int  `json:"docks"`
	Missing   int  `json:"missing"`
	Offline   int  `json:"offline"`
	Future    int  `json:"future"`
	Stale     int  `json:"stale"`
}

type Index struct {
	Receipt   Receipt
	stations  map[string]*station
	published time.Time
}
type station struct {
	point  bicing.Run
	status *report
}
type report struct {
	ID        string     `json:"station_id"`
	At        *time.Time `json:"last_reported"`
	Installed *bool      `json:"is_installed"`
	Renting   *bool      `json:"is_renting"`
	Returning *bool      `json:"is_returning"`
	Bikes     *int       `json:"num_vehicles_available"`
	Docks     *int       `json:"num_docks_available"`
}
type location struct {
	ID  string   `json:"station_id"`
	Lat *float64 `json:"lat"`
	Lon *float64 `json:"lon"`
}
type envelope[T any] struct {
	Version string    `json:"version"`
	Updated time.Time `json:"last_updated"`
	Data    struct {
		Stations []T `json:"stations"`
	} `json:"data"`
}
type capture struct {
	Info   []byte `json:"information"`
	Status []byte `json:"status"`
}

func fail(code, detail string) error { return &snapshot.Error{Code: code, Message: detail} }
func mismatch() error {
	return fail("digest_mismatch", "Bicing GBFS content differs from its SHA-256 pin")
}
func invalid() error { return fail("schema_changed", "invalid Barcelona GBFS 3.0 station data") }
func disk() error    { return fail("store_error", "cannot access private Bicing files") }

func decode[T any](b []byte, feed *envelope[T]) bool {
	return len(b) <= maxSource && tabular.UniqueJSON(b) && json.Unmarshal(b, feed) == nil && feed.Version == "3.0" && !feed.Updated.IsZero() && len(feed.Data.Stations) > 0 && len(feed.Data.Stations) <= 5000
}
func validID(s string) bool  { return len(s) > 0 && len(s) <= 160 && strings.TrimSpace(s) == s }
func validCount(n *int) bool { return n == nil || *n >= 0 && *n <= 10000 }

func parse(c capture, id string) (*Index, error) {
	var info envelope[location]
	var status envelope[report]
	if !decode(c.Info, &info) || !decode(c.Status, &status) {
		return nil, invalid()
	}
	idx := &Index{stations: make(map[string]*station), published: status.Updated}
	if info.Updated.After(idx.published) {
		idx.published = info.Updated
	}
	// Both feeds must describe the same short sampling window.
	if info.Updated.Sub(status.Updated).Abs() > freshness {
		return nil, fail("outside_coverage", "Bicing feeds differ by more than fifteen minutes")
	}
	idx.Receipt = Receipt{ID: id, InfoSHA: snapshot.Hash(c.Info), StatusSHA: snapshot.Hash(c.Status), InfoAt: info.Updated.UTC().Format(time.RFC3339Nano), StatusAt: status.Updated.UTC().Format(time.RFC3339Nano), Stations: len(info.Data.Stations), Statuses: len(status.Data.Stations)}
	for _, s := range info.Data.Stations {
		if !validID(s.ID) || idx.stations[s.ID] != nil || s.Lat == nil || s.Lon == nil || *s.Lat < 41 || *s.Lat > 42 || *s.Lon < 1 || *s.Lon > 3 {
			return nil, invalid()
		}
		idx.stations[s.ID] = &station{point: bicing.Run{Lat: *s.Lat, Lon: *s.Lon}}
	}
	seen := map[string]bool{}
	for i := range status.Data.Stations {
		r := &status.Data.Stations[i]
		if !validID(r.ID) || seen[r.ID] || !validCount(r.Bikes) || !validCount(r.Docks) {
			return nil, invalid()
		}
		seen[r.ID] = true
		if s := idx.stations[r.ID]; s != nil {
			s.status = r
		} else {
			idx.Receipt.Unlocated++
		}
	}
	return idx, nil
}

// Near returns counts only when both feeds had already been published.
// Stocks require an operational station and both observed counts. Zero
// stations means no usable observations, even if the numeric sums are zero.
func (idx *Index) Near(lat, lon, radius float64, at time.Time) (Nearby, error) {
	if idx == nil || at.IsZero() || math.IsNaN(lat) || math.IsNaN(lon) || math.IsNaN(radius) || lat < -90 || lat > 90 || lon < -180 || lon > 180 || radius <= 0 || radius > 10000 {
		return Nearby{}, fail("invalid_request", "expected WGS84 coordinates, a positive radius up to 10000 m and a timestamp")
	}
	if at.Before(idx.published) {
		return Nearby{}, nil
	}
	center := bicing.Run{Lat: lat, Lon: lon}
	out := Nearby{Published: true}
	for _, s := range idx.stations {
		if center.Distance(s.point) > radius {
			continue
		}
		out.Within++
		r := s.status
		switch {
		case r == nil || r.At == nil || r.At.IsZero() || r.Installed == nil || r.Renting == nil || r.Returning == nil || r.Bikes == nil || r.Docks == nil:
			out.Missing++
		case r.At.After(at):
			out.Future++
		case at.Sub(*r.At) > freshness:
			out.Stale++
		case !*r.Installed || !*r.Renting || !*r.Returning:
			out.Offline++
		default:
			out.Stations++
			out.Bikes += *r.Bikes
			out.Docks += *r.Docks
		}
	}
	return out, nil
}

func read(name string, limit int64) ([]byte, error) {
	st, err := os.Lstat(name)
	if err != nil || !st.Mode().IsRegular() {
		return nil, disk()
	}
	if st.Size() > limit {
		return nil, fail("budget_exceeded", "Bicing input too large")
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, disk()
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, disk()
	}
	return b, nil
}

// Import is CLI only. Neither paths nor network access are exposed to MCP.
func Import(root, infoFile, statusFile, infoSHA, statusSHA string) (Receipt, error) {
	if !snapshot.DigestPattern.MatchString(infoSHA) || !snapshot.DigestPattern.MatchString(statusSHA) {
		return Receipt{}, fail("invalid_request", "expected two SHA-256 pins")
	}
	info, err := read(infoFile, maxSource)
	if err != nil {
		return Receipt{}, err
	}
	status, err := read(statusFile, maxSource)
	if err != nil {
		return Receipt{}, err
	}
	if snapshot.Hash(info) != infoSHA || snapshot.Hash(status) != statusSHA {
		return Receipt{}, mismatch()
	}
	c := capture{Info: info, Status: status}
	raw, err := json.Marshal(c)
	if err != nil {
		return Receipt{}, invalid()
	}
	id := snapshot.Hash(raw)
	idx, err := parse(c, id)
	if err != nil {
		return Receipt{}, err
	}
	dir := filepath.Join(root, folder)
	if os.MkdirAll(dir, 0700) != nil {
		return Receipt{}, disk()
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return Receipt{}, disk()
	}
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return Receipt{}, disk()
	}
	defer os.Remove(f.Name())
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	if f.Close() != nil || err != nil || os.Chmod(f.Name(), 0400) != nil {
		return Receipt{}, disk()
	}
	if err := os.Link(f.Name(), filepath.Join(dir, id+".json")); err != nil {
		if !os.IsExist(err) {
			return Receipt{}, disk()
		}
		if _, err := Load(root, id); err != nil {
			return Receipt{}, err
		}
	}
	return idx.Receipt, nil
}

func Load(root, id string) (*Index, error) {
	if !snapshot.DigestPattern.MatchString(id) {
		return nil, fail("invalid_request", "expected a Bicing snapshot digest")
	}
	dir := filepath.Join(root, folder)
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return nil, disk()
	}
	raw, err := read(filepath.Join(dir, id+".json"), maxCapture)
	if err != nil {
		return nil, err
	}
	if snapshot.Hash(raw) != id {
		return nil, mismatch()
	}
	var c capture
	if json.Unmarshal(raw, &c) != nil {
		return nil, mismatch()
	}
	return parse(c, id)
}
