package portalcatalog

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

const matrixVersion = "catalog-matrix/v1"
const matrixFolder = "catalog-matrices"
const maxChecks = 5_000_000
const maxCompressed = 128 << 20

type MatrixRequest struct {
	CatalogID string  `json:"catalog_id"`
	Radius    float64 `json:"pair_radius_m"`
}
type MatrixCounts struct {
	Candidates     int            `json:"candidates"`
	Measured       int            `json:"measured"`
	Matched        int            `json:"matched"`
	PartialMatches int            `json:"partial_matches"`
	SharedMatches  int            `json:"shared_source_matches"`
	RowPairs       int64          `json:"row_pairs"`
	Status         map[string]int `json:"status"`
}
type MatrixSummary struct {
	Version         string                   `json:"version"`
	Request         MatrixRequest            `json:"request"`
	Datasets        int                      `json:"datasets"`
	Availability    map[string]int           `json:"availability"`
	VerifiedPages   int                      `json:"verified_pages"`
	WithAxes        int                      `json:"with_axes"`
	WithMatches     int                      `json:"with_matches"`
	CandidatePairs  int                      `json:"candidate_pairs"`
	MeasuredPairs   int                      `json:"measured_pairs"`
	MatchedPairs    int                      `json:"matched_pairs"`
	Checks          int                      `json:"checks"`
	ReferenceChecks int                      `json:"reference_checks"`
	Modes           map[string]*MatrixCounts `json:"modes"`
	SourcesSHA256   string                   `json:"sources_sha256"`
	DataSHA256      string                   `json:"data_sha256"`
	Note            string                   `json:"note"`
	MatrixID        string                   `json:"matrix_id,omitempty"`
}
type MatrixSource struct {
	Portal   string   `json:"portal"`
	Dataset  string   `json:"dataset_id"`
	Status   string   `json:"status"`
	Capture  string   `json:"capture_id,omitempty"`
	Rows     int      `json:"rows"`
	Modes    []string `json:"modes"`
	Partners int      `json:"matched_partners"`
}

var matrixHeader = []string{"left", "right", "mode", "grain", "spatial", "status", "total_pairs", "partial", "shared_source", "left_eligible", "right_eligible", "left_matched", "right_matched", "cardinality"}

func measured(status string) bool {
	return status == "matched" || status == "no_overlap" || status == "no_eligible_rows"
}

func verifyEntry(ctx context.Context, root string, e Entry) (*portaljoin.BatchCapture, error) {
	if e.Status != "sampled" && e.Status != "empty" {
		if len(e.Modes) > 0 {
			return nil, fail("digest_mismatch", "unexpected modes on unavailable dataset")
		}
		return nil, nil
	}
	if _, err := VerifiedPage(ctx, root, e); err != nil {
		return nil, err
	}
	if len(e.Modes) == 0 {
		return nil, nil
	}
	c, err := portaljoin.PrepareCapture(ctx, root, e.CaptureID)
	if err != nil {
		return nil, err
	}
	if !c.Matches(e.Portal, e.DatasetID, e.Rows) {
		return nil, fail("digest_mismatch", "incorrect batch identity")
	}
	return c, nil
}

// VerifyCatalog reads only local capture IDs. A failure at any point leaves
// no published matrix. The source store and the destination can be separate.
func VerifyCatalog(ctx context.Context, root, dest string, q MatrixRequest) (MatrixSummary, error) {
	if dest == "" || !(q.Radius >= 1 && q.Radius <= 10000) {
		return MatrixSummary{}, fail("invalid_request", "provide a destination and pair_radius_m from 1 to 10000")
	}
	idx, err := load(root, q.CatalogID)
	if err != nil {
		return MatrixSummary{}, err
	}
	if len(idx.Entries) > 20000 {
		return MatrixSummary{}, fail("budget_exceeded", "at most 20000 catalog entries")
	}
	stats := Assemble(idx.Entries).Stats
	if !maps.Equal(stats.Status, idx.Stats.Status) || !maps.Equal(stats.Pairs, idx.Stats.Pairs) || stats.CompatiblePairs != idx.Stats.CompatiblePairs {
		return MatrixSummary{}, fail("digest_mismatch", "catalog pair statistics differ")
	}
	n := 0
	for _, v := range stats.Pairs {
		n += v
	}
	if n > maxChecks {
		return MatrixSummary{}, fail("budget_exceeded", "more than five million mode checks")
	}
	parent := filepath.Join(dest, matrixFolder)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return MatrixSummary{}, err
	}
	if info, err := os.Lstat(parent); err != nil || !info.IsDir() {
		return MatrixSummary{}, fail("store_error", "invalid matrix directory")
	}
	dir, err := os.MkdirTemp(parent, ".pending-")
	if err != nil {
		return MatrixSummary{}, err
	}
	defer os.RemoveAll(dir)
	f, err := os.OpenFile(filepath.Join(dir, "pairs.csv.gz"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return MatrixSummary{}, err
	}
	defer f.Close()
	h := sha256.New()
	gz, _ := gzip.NewWriterLevel(io.MultiWriter(f, h), gzip.BestSpeed)
	w := csv.NewWriter(gz)
	if err = w.Write(matrixHeader); err != nil {
		return MatrixSummary{}, err
	}
	result, src, err := sweep(ctx, root, idx, q, w)
	if err != nil {
		return MatrixSummary{}, err
	}
	w.Flush()
	if err = w.Error(); err != nil {
		return MatrixSummary{}, err
	}
	if err = gz.Close(); err != nil {
		return MatrixSummary{}, err
	}
	if info, err := f.Stat(); err != nil || info.Size() > maxCompressed {
		return MatrixSummary{}, fail("budget_exceeded", "cannot verify compressed matrix within 128 MiB")
	}
	if err = f.Close(); err != nil {
		return MatrixSummary{}, err
	}
	if result.CandidatePairs != stats.CompatiblePairs || result.Checks != n {
		return MatrixSummary{}, fail("digest_mismatch", "catalog and checked pair counts differ")
	}
	for mode, v := range stats.Pairs {
		if v != 0 && (result.Modes[mode] == nil || result.Modes[mode].Candidates != v) {
			return MatrixSummary{}, fail("digest_mismatch", "mode count differs from catalog")
		}
	}
	result.DataSHA256 = hex.EncodeToString(h.Sum(nil))
	data, err := json.Marshal(src)
	if err != nil {
		return MatrixSummary{}, err
	}
	result.SourcesSHA256 = snapshot.Hash(data)
	if len(data) > maxCatalog {
		return MatrixSummary{}, fail("budget_exceeded", "matrix source index exceeds 64 MiB")
	}
	if err = os.WriteFile(filepath.Join(dir, "sources.json"), data, 0600); err != nil {
		return MatrixSummary{}, err
	}
	data, err = json.Marshal(result)
	if err != nil {
		return MatrixSummary{}, err
	}
	result.MatrixID = snapshot.Hash(data)
	if err = os.WriteFile(filepath.Join(dir, "receipt.json"), data, 0600); err != nil {
		return MatrixSummary{}, err
	}
	if err = ctx.Err(); err != nil {
		return MatrixSummary{}, err
	}
	final := filepath.Join(parent, result.MatrixID)
	if _, err = os.Lstat(final); !os.IsNotExist(err) {
		return MatrixSummary{}, fail("store_error", "matrix already installed. Use a fresh output store")
	}
	if err = os.Rename(dir, final); err != nil {
		return MatrixSummary{}, err
	}
	return result, nil
}

func sweep(ctx context.Context, root string, idx Index, q MatrixRequest, w *csv.Writer) (MatrixSummary, []MatrixSource, error) {
	s := MatrixSummary{Version: matrixVersion, Request: q, Datasets: len(idx.Entries), Availability: idx.Stats.Status, Modes: map[string]*MatrixCounts{}, Note: "All automatic mode candidates on verified catalog pages. Pairs count distinct dataset partners. A match can involve partial queries, shared metadata and repeated observations. Verify semantics and intended scope separately."}
	sources := make([]MatrixSource, s.Datasets)
	pages := make([]*portaljoin.BatchCapture, s.Datasets)
	var active []int
	retainedRows, retainedCells := 0, 0
	for i, e := range idx.Entries {
		if err := ctx.Err(); err != nil {
			return s, nil, err
		}
		page, err := verifyEntry(ctx, root, e)
		if err != nil {
			return s, nil, fmt.Errorf("entry %d %s/%s: %w", i, e.Portal, e.DatasetID, err)
		}
		sources[i] = MatrixSource{Portal: e.Portal, Dataset: e.DatasetID, Status: e.Status, Capture: e.CaptureID, Rows: e.Rows, Modes: e.Modes}
		if e.Status == "sampled" || e.Status == "empty" {
			s.VerifiedPages++
		}
		if page != nil {
			retainedRows += e.Rows
			retainedCells += e.Rows * len(e.Profile.Columns)
			if retainedRows > 200000 || retainedCells > 4000000 {
				return s, nil, fail("budget_exceeded", "catalog preparation exceeds 200000 active rows or four million profiled cells")
			}
			pages[i] = page
			active = append(active, i)
		}
	}
	s.WithAxes = len(active)
	seen := map[string]bool{}
	for pos, i := range active {
		a := idx.Entries[i]
		for _, j := range active[pos+1:] {
			b := idx.Entries[j]
			candidate, checked, hit := false, false, false
			for _, mode := range Modes(a, b) {
				sg, ok := Compatible(a, b, mode, 0)
				if !ok {
					continue
				}
				if sg.NeedsRadius {
					sg, ok = Compatible(a, b, mode, q.Radius)
				}
				if !ok || sg.Join == nil {
					return s, nil, fail("digest_mismatch", "missing catalog join")
				}
				candidate = true
				result, err := pages[i].Check(ctx, pages[j], *sg.Join)
				if err != nil {
					return s, nil, fmt.Errorf("pair %d/%d %s: %w", i, j, mode, err)
				}
				k := mode + "/" + result.Status
				if !seen[k] || s.Checks%10000 == 0 {
					if err = reference(ctx, root, *sg.Join, result); err != nil {
						return s, nil, fmt.Errorf("pair %d/%d %s: %w", i, j, mode, err)
					}
					s.ReferenceChecks++
					seen[k] = true
				}
				s.Checks++
				counts := s.Modes[mode]
				if counts == nil {
					counts = &MatrixCounts{Status: map[string]int{}}
					s.Modes[mode] = counts
				}
				counts.Candidates++
				counts.Status[result.Status]++
				spatial := sg.SpatialPredicate
				if sg.Join.PairRadiusM > 0 {
					spatial = "radius"
				}
				row := []string{strconv.Itoa(i), strconv.Itoa(j), mode, sg.Grain, spatial, result.Status, "", "", "", "", "", "", "", ""}
				if measured(result.Status) {
					checked = true
					counts.Measured++
					counts.RowPairs += int64(result.TotalPairs)
					row[6] = strconv.Itoa(result.TotalPairs)
					row[7] = strconv.FormatBool(result.Partial)
					row[8] = strconv.FormatBool(result.SharedSource)
					row[9] = strconv.Itoa(result.LeftEligible)
					row[10] = strconv.Itoa(result.RightEligible)
					row[11] = strconv.Itoa(result.LeftMatched)
					row[12] = strconv.Itoa(result.RightMatched)
					row[13] = result.Cardinality
					if result.Status == "matched" {
						hit = true
						counts.Matched++
						if result.Partial {
							counts.PartialMatches++
						}
						if result.SharedSource {
							counts.SharedMatches++
						}
					}
				}
				if err = w.Write(row); err != nil {
					return s, nil, err
				}
			}
			if candidate {
				s.CandidatePairs++
			}
			if checked {
				s.MeasuredPairs++
			}
			if hit {
				s.MatchedPairs++
				sources[i].Partners++
				sources[j].Partners++
			}
		}
	}
	for _, v := range sources {
		if v.Partners > 0 {
			s.WithMatches++
		}
	}
	return s, sources, nil
}

func reference(ctx context.Context, root string, q portaljoin.Request, x portaljoin.BatchResult) error {
	v, err := portaljoin.CheckCompatibility(ctx, root, portaljoin.CompatibilityRequest{Mode: "exact", Request: q})
	if err != nil {
		return err
	}
	if v.Status != x.Status || measured(x.Status) && (v.TotalPairs == nil || *v.TotalPairs != x.TotalPairs || *v.Partial != x.Partial || v.SharedSource != x.SharedSource || v.Cardinality != x.Cardinality || v.Left.MatchedRows != x.LeftMatched || v.Right.MatchedRows != x.RightMatched || v.Left.EligibleRows != x.LeftEligible || v.Right.EligibleRows != x.RightEligible) {
		return fail("verification_failed", "batch result differs from the ordinary compatibility check")
	}
	return nil
}

// VerifiedPage reconstructs a saved sample and rechecks its binding to the index.
func VerifiedPage(ctx context.Context, root string, e Entry) (portals.Result, error) {
	if e.Status != "sampled" && e.Status != "empty" {
		return portals.Result{}, fail("invalid_request", "no saved sample for this entry")
	}
	p, err := portals.Replay(ctx, root, portals.Lookup{ID: e.CaptureID})
	if err != nil {
		return portals.Result{}, err
	}
	id := p.Request.DatasetID
	if p.Portal == "idescat" && strings.Count(id, "/") == 3 {
		id = id[:strings.LastIndexByte(id, '/')]
	}
	if len(p.Datasets) != 1 || p.Portal != e.Portal || (id != e.DatasetID && p.Datasets[0].ID != e.DatasetID) || len(p.Rows) != e.Rows || (e.Status == "sampled") != (e.Rows > 0) || p.More != e.More {
		return portals.Result{}, fail("digest_mismatch", "capture identity or coverage differs from catalog")
	}
	fields, err := Profile(p)
	if err != nil {
		return portals.Result{}, err
	}
	a, _ := json.Marshal(fields)
	b, _ := json.Marshal(e.Profile)
	if e.Profile == nil || !slices.Equal(a, b) || !slices.Equal(e.Modes, Modes(e, e)) {
		return portals.Result{}, fail("digest_mismatch", "capture profile differs from catalog")
	}
	return p, nil
}
