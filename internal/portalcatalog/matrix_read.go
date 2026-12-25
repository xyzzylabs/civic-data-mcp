package portalcatalog

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
)

type MatrixQuery struct {
	MatrixID     string `json:"matrix_id"`
	Mode         string `json:"mode,omitempty"`
	Status       string `json:"status,omitempty" jsonschema:"Default matched. Use all to include empty and unresolved checks."`
	CaptureID    string `json:"capture_id,omitempty" jsonschema:"Find partners for one verified page on either side."`
	CompleteOnly bool   `json:"complete_only,omitempty" jsonschema:"Measured checks with both query pages complete. This cannot establish full publisher coverage."`
	Offset       int    `json:"offset,omitempty"`
	Limit        int    `json:"limit,omitempty"`
}

type MatrixHit struct {
	Left         MatrixSource        `json:"left"`
	Right        MatrixSource        `json:"right"`
	Mode         string              `json:"mode"`
	Status       string              `json:"status"`
	Partial      *bool               `json:"partial,omitempty"`
	SharedSource *bool               `json:"shared_source,omitempty"`
	TotalPairs   *int                `json:"total_pairs,omitempty"`
	Cardinality  string              `json:"cardinality,omitempty"`
	Join         *portaljoin.Request `json:"join,omitempty" jsonschema:"Replay on the original verified source store, which can differ from this matrix store."`
}

type MatrixPage struct {
	Summary    MatrixSummary `json:"summary"`
	Query      MatrixQuery   `json:"query"`
	Total      int           `json:"total" jsonschema:"Filtered mode checks. One dataset pair can occur in several modes."`
	Checks     []MatrixHit   `json:"checks"`
	NextOffset *int          `json:"next_offset,omitempty"`
	SHA256     string        `json:"result_sha256,omitempty"`
}

func matrixFile(dir, name string, limit int64) (*os.File, error) {
	path := filepath.Join(dir, name)
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > limit {
		return nil, fail("matrix_unavailable", "missing, invalid or oversized matrix file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fail("matrix_unavailable", "cannot open matrix")
	}
	return f, nil
}

func decodeMatrixFile(dir, name, id string, limit int64, out any) error {
	f, err := matrixFile(dir, name, limit)
	if err != nil {
		return err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(raw)) > limit || snapshot.Hash(raw) != id || json.Unmarshal(raw, out) != nil {
		return fail("digest_mismatch", "invalid matrix metadata")
	}
	return nil
}

func MatrixStatuses() []string {
	return []string{"matched", "no_overlap", "no_eligible_rows", "insufficient_precision", "needs_review", "partial_query", "all"}
}

func ReadMatrix(ctx context.Context, root string, q MatrixQuery) (MatrixPage, error) {
	if q.Status == "" {
		q.Status = "matched"
	}
	if q.Limit == 0 {
		q.Limit = 10
	}
	if q.Offset < 0 || q.Offset > maxChecks || q.Limit < 1 || q.Limit > 20 || !slices.Contains(MatrixStatuses(), q.Status) || !slices.Contains([]string{"", "time", "space", "municipality", "space_time", "municipality_time"}, q.Mode) ||
		!snapshot.DigestPattern.MatchString(q.MatrixID) || q.CaptureID != "" && !snapshot.DigestPattern.MatchString(q.CaptureID) {
		return MatrixPage{}, fail("invalid_request", "invalid matrix filters or pagination")
	}
	out := MatrixPage{Query: q, Checks: []MatrixHit{}}
	err := out.read(ctx, root)
	if err != nil {
		return MatrixPage{}, err
	}
	b, err := json.Marshal(out)
	if err != nil || len(b)+100 > 512<<10 {
		return MatrixPage{}, fail("budget_exceeded", "reduce matrix page size")
	}
	out.SHA256 = snapshot.Hash(b)
	return out, nil
}

func (out *MatrixPage) read(ctx context.Context, root string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	q := out.Query
	parent := filepath.Join(root, matrixFolder)
	dir := filepath.Join(parent, q.MatrixID)
	for _, d := range []string{parent, dir} {
		if st, err := os.Lstat(d); err != nil || !st.IsDir() {
			return fail("matrix_unavailable", "missing matrix store or ID")
		}
	}
	s := &out.Summary
	if err := decodeMatrixFile(dir, "receipt.json", q.MatrixID, 128<<10, s); err != nil {
		return err
	}
	if s.Version != matrixVersion || s.Checks < 0 || s.Checks > maxChecks || s.Datasets < 0 || s.Datasets > 20000 {
		return fail("digest_mismatch", "invalid matrix header")
	}
	s.MatrixID = q.MatrixID
	var sources []MatrixSource
	if err := decodeMatrixFile(dir, "sources.json", s.SourcesSHA256, 64<<20, &sources); err != nil {
		return err
	}
	if len(sources) != s.Datasets {
		return fail("digest_mismatch", "matrix sources differ")
	}
	if q.CaptureID != "" && !slices.ContainsFunc(sources, func(s MatrixSource) bool { return s.Capture == q.CaptureID }) {
		return fail("capture_not_found", "capture absent from matrix")
	}
	// Hash the compressed bytes before decoding any rows. Work only on that
	// private copy, even if an operator replaces the original during a read.
	f, err := matrixFile(dir, "pairs.csv.gz", maxCompressed)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxCompressed+1))
	if err != nil || len(b) > maxCompressed || snapshot.Hash(b) != s.DataSHA256 {
		return fail("digest_mismatch", "matrix rows differ from receipt")
	}
	return out.scan(ctx, b, sources)
}

func (out *MatrixPage) scan(ctx context.Context, b []byte, sources []MatrixSource) error {
	q := out.Query
	invalid := fail("digest_mismatch", "invalid matrix row or length")
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return invalid
	}
	defer gz.Close()
	reader := csv.NewReader(io.LimitReader(gz, int64(out.Summary.Checks+1)*256))
	reader.ReuseRecord = true
	header, err := reader.Read()
	if err != nil || !slices.Equal(header, matrixHeader) {
		return invalid
	}
	for i := 0; i < out.Summary.Checks; i++ {
		if i%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		row, err := reader.Read()
		if err != nil {
			return invalid
		}
		if q.Mode != "" && q.Mode != row[2] || q.Status != "all" && q.Status != row[5] || q.CompleteOnly && row[7] != "false" {
			continue
		}
		left, e1 := strconv.Atoi(row[0])
		right, e2 := strconv.Atoi(row[1])
		if e1 != nil || e2 != nil || left < 0 || right <= left || right >= len(sources) {
			return invalid
		}
		a, c := sources[left], sources[right]
		if q.CaptureID != "" && q.CaptureID != a.Capture && q.CaptureID != c.Capture {
			continue
		}
		out.Total++
		if out.Total <= q.Offset || len(out.Checks) >= q.Limit {
			continue
		}
		hit := MatrixHit{Left: a, Right: c, Mode: row[2], Status: row[5], Cardinality: row[13]}
		if measured(hit.Status) {
			total, e1 := strconv.Atoi(row[6])
			partial, e2 := strconv.ParseBool(row[7])
			shared, e3 := strconv.ParseBool(row[8])
			if e1 != nil || e2 != nil || e3 != nil {
				return invalid
			}
			hit.TotalPairs, hit.Partial, hit.SharedSource = &total, &partial, &shared
			join := portaljoin.Request{Left: portaljoin.Input{CaptureIDs: []string{a.Capture}}, Right: portaljoin.Input{CaptureIDs: []string{c.Capture}}, Grain: row[3], SameMunicipality: strings.HasPrefix(hit.Mode, "municipality")}
			if row[4] == "radius" {
				join.PairRadiusM = out.Summary.Request.Radius
			} else {
				join.SpatialPredicate = row[4]
			}
			hit.Join = &join
		}
		out.Checks = append(out.Checks, hit)
	}
	if _, err = reader.Read(); err != io.EOF {
		return invalid
	}
	if n := q.Offset + len(out.Checks); n < out.Total {
		out.NextOffset = &n
	}
	return ctx.Err()
}
