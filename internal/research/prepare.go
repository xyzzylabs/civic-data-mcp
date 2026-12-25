package research

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type Gap struct {
	From  string `json:"from_utc"`
	Until string `json:"until_utc"`
}
type Stats struct {
	Channel
	UsableIDHours      int   `json:"usable_id_hours"`
	KnownActiveIDHours int   `json:"known_active_id_hours"`
	UsableHours        int   `json:"usable_hours"`
	Gaps               []Gap `json:"gaps,omitempty"`
}

func (s *Stats) addGap(at time.Time) {
	start := at.UTC().Format(time.RFC3339)
	end := at.Add(time.Hour).UTC().Format(time.RFC3339)
	if n := len(s.Gaps); n > 0 && s.Gaps[n-1].Until == start {
		s.Gaps[n-1].Until = end
		return
	}
	s.Gaps = append(s.Gaps, Gap{start, end})
}

type MonthStats struct {
	Month               string            `json:"month"`
	Missing             map[string]string `json:"missing,omitempty"`
	Hours               int               `json:"hours"`
	Noise               Stats             `json:"noise"`
	Bicing              Stats             `json:"bicing"`
	BothHours           int               `json:"both_reporting_hours"`
	BothUsableHours     int               `json:"both_usable_hours"`
	CellHours           int               `json:"cell_hours"`
	EmptyCellHours      int               `json:"empty_cell_hours"`
	BothCellHours       int               `json:"both_reporting_cell_hours"`
	BothUsableCellHours int               `json:"both_usable_cell_hours"`
	Files               []File            `json:"files"`
}
type Dataset struct {
	ID          string       `json:"dataset_sha256,omitempty"`
	Schema      string       `json:"schema"`
	Engine      string       `json:"engine_version"`
	IndexID     string       `json:"index_id"`
	BoundarySHA string       `json:"boundary_sha256"`
	Cells       int          `json:"cells"`
	Hours       int          `json:"hours"`
	CellHours   int          `json:"cell_hours"`
	Months      []MonthStats `json:"months"`
	Rules       []string     `json:"rules"`
}

func makeMonth(ctx context.Context, root, stage string, idx IndexReceipt, seq, offset int, g grid, key []byte) (MonthStats, error) {
	m := idx.Plan.Months[seq]
	start, end, _ := snapshot.Month(m.Name, zone)
	n := int(end.Sub(start).Hours())
	stats := MonthStats{Month: m.Name, Hours: n, CellHours: n * len(g.IDs), Missing: m.Missing}
	f, err := openPart(root, idx.Parts[seq])
	if err != nil {
		return stats, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return stats, mismatch()
	}
	defer z.Close()
	d := json.NewDecoder(io.LimitReader(z, 1<<30))
	var summary [2]Channel
	if d.Decode(&summary) != nil {
		return stats, mismatch()
	}
	stats.Noise.Channel = summary[0]
	stats.Bicing.Channel = summary[1]
	a := assembler{period: m.Name, grid: g, key: key, tables: map[string]*table{}, cells: make([][2]bucket, len(g.IDs)), sensors: map[string]string{}, sites: map[xy]site{}}
	for _, kind := range kinds {
		t, err := createTable(stage, seq, kind)
		if err != nil {
			return stats, err
		}
		defer t.file.Close()
		a.tables[kind] = t
	}
	for i, c := range g.Cells {
		a.tables["private"].push([]string{"area", g.IDs[i], "", "", "", number(c.X*step + step/2), number(c.Y*step + step/2), "", ""})
	}
	for i := range n {
		if ctx.Err() != nil {
			return stats, ctx.Err()
		}
		var current frame
		if d.Decode(&current) != nil {
			return stats, mismatch()
		}
		if err := a.hour(&stats, start.Add(time.Duration(i)*time.Hour), offset+i, current); err != nil {
			return stats, err
		}
	}
	if d.Decode(new(frame)) != io.EOF {
		return stats, mismatch()
	}
	for _, kind := range kinds {
		file, err := a.tables[kind].finish(kind)
		if err != nil {
			return stats, err
		}
		stats.Files = append(stats.Files, file)
	}
	if stats.Files[0].Rows != stats.CellHours {
		return stats, mismatch()
	}
	return stats, nil
}

// Prepare writes a complete private export. The index and source archives
// never enter the measurement tables. Publish by atomic directory rename.
func Prepare(ctx context.Context, root, raw, id, keyPath, version string, workers int, progress io.Writer) (Dataset, error) {
	var dataset Dataset
	idx, err := readIndex(root, id)
	if err != nil {
		return dataset, err
	}
	key, err := readFile(keyPath, 32)
	if err != nil || len(key) != 32 {
		return dataset, invalid("provide a private file with 32 random bytes for opaque keys")
	}
	if err = checkDirectory(raw); err != nil {
		return dataset, err
	}
	boundary, err := readFile(filepath.Join(raw, boundaryFile), 16<<20)
	if err != nil {
		return dataset, err
	}
	if snapshot.Hash(boundary) != idx.Plan.Boundary.SHA || int64(len(boundary)) != idx.Plan.Boundary.Bytes {
		return dataset, mismatch()
	}
	g, err := makeGrid(boundary, key)
	if err != nil {
		return dataset, err
	}
	dir := filepath.Join(root, "research")
	if err = makePrivate(dir); err != nil {
		return dataset, err
	}
	stage, err := os.MkdirTemp(dir, ".working-")
	if err != nil {
		return dataset, err
	}
	defer os.RemoveAll(stage)
	dataset = Dataset{Schema: Schema, Engine: version, IndexID: id, BoundarySHA: idx.Plan.Boundary.SHA, Cells: len(g.Cells), Months: make([]MonthStats, len(idx.Plan.Months)), Rules: []string{
		"Every elapsed UTC hour of the Madrid civil month, including missing publications and repeated hours. Intersection with the pinned district edition does not establish historical boundaries.",
		"250 m cells in EPSG:25831. Include known sensor locations within 500 m of the cell centre. Empty values are unknown. See the eligibility reason before using denominators.",
		"Noise uses the median of at least 45 distinct uncontested minute levels per instrument in dB. Bicing uses absolute change in available fraction at stable stations with fresh reports spanning at least 30 minutes.",
		"Panel medians describe usable instruments. The normalized sensor and site tables retain individual observations. Network-wide presence can come from different places. This export includes private mappings and is not certified for blinded use.",
	}}
	offsets := make([]int, len(dataset.Months))
	for i, m := range idx.Plan.Months {
		offsets[i] = dataset.Hours
		start, end, _ := snapshot.Month(m.Name, zone)
		dataset.Hours += int(end.Sub(start).Hours())
	}
	dataset.CellHours = dataset.Hours * dataset.Cells
	var mu sync.Mutex
	err = parallel(ctx, len(dataset.Months), workers, func(ctx context.Context, i int) error {
		result, e := makeMonth(ctx, root, stage, idx, i, offsets[i], g, key)
		if e != nil {
			return e
		}
		dataset.Months[i] = result
		if progress != nil {
			mu.Lock()
			fmt.Fprintf(progress, "%s exported %d cell-hours, both usable %d\n", result.Month, result.CellHours, result.BothUsableCellHours)
			mu.Unlock()
		}
		return nil
	})
	if err != nil {
		return Dataset{}, err
	}
	idx.ID = ""
	indexBytes, err := json.Marshal(idx)
	if err != nil || snapshot.Hash(append(indexBytes, '\n')) != id {
		return Dataset{}, mismatch()
	}
	if err = os.WriteFile(filepath.Join(stage, "inputs.json"), append(indexBytes, '\n'), 0400); err != nil {
		return Dataset{}, err
	}
	b, err := json.Marshal(dataset)
	if err != nil || len(b) > maxManifest {
		return Dataset{}, problem("budget_exceeded", "research dataset receipt too large")
	}
	dataset.ID = snapshot.Hash(b)
	if err = os.WriteFile(filepath.Join(stage, "coverage.json"), b, 0400); err != nil {
		return Dataset{}, err
	}
	dest := filepath.Join(dir, dataset.ID)
	if _, err = os.Lstat(dest); os.IsNotExist(err) {
		if err = os.Rename(stage, dest); err != nil {
			return Dataset{}, err
		}
	} else if err != nil {
		return Dataset{}, err
	}
	return Verify(ctx, root, dataset.ID)
}
