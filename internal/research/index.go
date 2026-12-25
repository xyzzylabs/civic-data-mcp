package research

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type IndexReceipt struct {
	ID    string   `json:"index_id,omitempty"`
	Plan  Plan     `json:"plan"`
	Parts []string `json:"monthly_sha256"`
}
type frame struct {
	Noise []Reading `json:"noise"`
	Bikes []Reading `json:"bicing"`
}

func makePrivate(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	return checkDirectory(path)
}
func checkDirectory(path string) error {
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() {
		return problem("missing_file", "expected a real research directory")
	}
	return nil
}
func atomicFile(dir, ext string, write func(io.Writer) error) (string, error) {
	f, err := os.CreateTemp(dir, ".working-")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	w := bufio.NewWriterSize(f, 1<<18)
	err = write(w)
	if err == nil {
		err = w.Flush()
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return "", err
	}
	id, _, err := fileHash(f.Name(), maxTable)
	if err != nil {
		return "", err
	}
	if err = os.Chmod(f.Name(), 0400); err != nil {
		return "", err
	}
	dest := filepath.Join(dir, id+ext)
	if err = os.Link(f.Name(), dest); err != nil {
		if !os.IsExist(err) {
			return "", err
		}
		if old, _, e := fileHash(dest, maxTable); e != nil || old != id {
			return "", mismatch()
		}
	}
	return id, nil
}

func parallel(ctx context.Context, n, workers int, fn func(context.Context, int) error) error {
	if workers < 1 || workers > 4 {
		return invalid("expected 1..4 concurrent months")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	var first error
	var once sync.Once
	for w := range min(n, workers) {
		wg.Go(func() {
			for i := w; i < n && ctx.Err() == nil; i += workers {
				if err := fn(ctx, i); err != nil {
					once.Do(func() { first = err; cancel() })
					return
				}
			}
		})
	}
	wg.Wait()
	if first != nil {
		return first
	}
	return ctx.Err()
}

// Index verifies every declared input, then writes one immutable, content-
// addressed stream per month. A failed batch never publishes an index ID.
func Index(ctx context.Context, root, raw, manifest string, workers int, progress io.Writer) (IndexReceipt, error) {
	plan, err := loadPlan(manifest)
	if err != nil {
		return IndexReceipt{}, err
	}
	if err = checkDirectory(raw); err != nil {
		return IndexReceipt{}, err
	}
	if err = plan.Boundary.verify(raw); err != nil {
		return IndexReceipt{}, err
	}
	if err = plan.Register.verify(raw); err != nil {
		return IndexReceipt{}, err
	}
	dir := filepath.Join(root, "research-index")
	if err = makePrivate(dir); err != nil {
		return IndexReceipt{}, err
	}
	r := IndexReceipt{Plan: plan, Parts: make([]string, len(plan.Months))}
	var mu sync.Mutex
	err = parallel(ctx, len(plan.Months), workers, func(ctx context.Context, i int) error {
		m := plan.Months[i]
		start, channels, err := loadMonth(ctx, raw, m)
		if err != nil {
			return fmt.Errorf("%s: %w", m.Name, err)
		}
		n := int(start.AddDate(0, 1, 0).Sub(start).Hours())
		for j := range channels {
			if len(channels[j].Hours) == 0 {
				channels[j].Hours = make([][]Reading, n)
			}
			if len(channels[j].Hours) != n {
				return mismatch()
			}
		}
		id, err := atomicFile(dir, ".json.gz", func(w io.Writer) error {
			z, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
			e := json.NewEncoder(z)
			if err := e.Encode(channels); err != nil {
				return err
			}
			for h := range n {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if err := e.Encode(frame{channels[0].Hours[h], channels[1].Hours[h]}); err != nil {
					return err
				}
			}
			return z.Close()
		})
		if err != nil {
			return err
		}
		r.Parts[i] = id
		if progress != nil {
			mu.Lock()
			fmt.Fprintf(progress, "%s verified, noise %d h, Bicing %d h\n", m.Name, channels[0].Occupied, channels[1].Occupied)
			mu.Unlock()
		}
		return nil
	})
	if err != nil {
		return IndexReceipt{}, err
	}
	if err = plan.Register.verify(raw); err != nil {
		return IndexReceipt{}, err
	}
	r.ID, err = atomicFile(dir, ".json", func(w io.Writer) error { return json.NewEncoder(w).Encode(r) })
	return r, err
}

func readIndex(root, id string) (IndexReceipt, error) {
	var r IndexReceipt
	if !snapshot.DigestPattern.MatchString(id) {
		return r, invalid("expected index_id")
	}
	dir := filepath.Join(root, "research-index")
	if err := checkDirectory(dir); err != nil {
		return r, err
	}
	b, err := readFile(filepath.Join(dir, id+".json"), maxManifest)
	if err != nil {
		return r, err
	}
	if snapshot.Hash(b) != id || json.Unmarshal(b, &r) != nil || r.ID != "" || r.Plan.validate() != nil || len(r.Parts) != len(r.Plan.Months) {
		return r, mismatch()
	}
	for _, v := range r.Parts {
		if !snapshot.DigestPattern.MatchString(v) {
			return r, mismatch()
		}
	}
	r.ID = id
	return r, nil
}
func openPart(root, id string) (*os.File, error) {
	file := filepath.Join(root, "research-index", id+".json.gz")
	h, _, err := fileHash(file, maxTable)
	if err != nil {
		return nil, err
	}
	if h != id {
		return nil, mismatch()
	}
	return fileReader(file, maxTable)
}
