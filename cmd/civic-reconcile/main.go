// Command civic-reconcile checks a pinned measurement summary against an
// isolated window and the original private panel. Only the operator runs it.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/research"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
	"github.com/xyzzylabs/civic-data-mcp/internal/window"
)

const maxRows = 2_000_000

type options struct {
	store, dataset, run, receipt, summary, pin string
	from, hours                                int
}

type proof struct {
	Schema       string `json:"schema"`
	Status       string `json:"status"`
	Dataset      string `json:"dataset_sha256"`
	Receipt      string `json:"receipt_sha256"`
	View         string `json:"view_sha256"`
	Mapping      string `json:"mapping_sha256"`
	Summary      string `json:"summary_sha256"`
	Measurements string `json:"measurements_sha256"`
	From         int    `json:"from"`
	Hours        int    `json:"hours"`
	Areas        int    `json:"areas"`
	Rows         int    `json:"rows"`
	Both         int    `json:"both_usable"`
	Start        string `json:"from_utc"`
	End          string `json:"until_utc"`
}

func directory(path string) bool {
	st, e := os.Lstat(filepath.Clean(path))
	return e == nil && st.IsDir()
}

// Reject omitted, null, extra and duplicate fields, even if an omitted count
// would deserialize to the right zero value.
func readPinned(path, pin string, limit int64, dst any) bool {
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Size() < 1 || st.Size() > limit {
		return false
	}
	f, e := os.Open(path)
	if e != nil {
		return false
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || int64(len(raw)) != st.Size() || snapshot.Hash(raw) != pin || !tabular.UniqueJSON(raw) || json.Unmarshal(raw, dst) != nil {
		return false
	}
	checked, e := json.Marshal(dst)
	var input, expected any
	return e == nil && json.Unmarshal(raw, &input) == nil && json.Unmarshal(checked, &expected) == nil && reflect.DeepEqual(input, expected)
}

func verify(ctx context.Context, o options) (proof, error) {
	if !snapshot.DigestPattern.MatchString(o.dataset) || !snapshot.DigestPattern.MatchString(o.receipt) || !snapshot.DigestPattern.MatchString(o.pin) || o.from < 0 || o.hours < 1 || o.hours > 18000 || !directory(o.run) || !directory(filepath.Join(o.run, "view")) || !directory(o.store) {
		return proof{}, errors.New("invalid paths, pins or elapsed interval")
	}
	var client summary
	var receipt research.ViewReceipt
	if !readPinned(o.summary, o.pin, 4096, &client) || !readPinned(filepath.Join(o.run, "receipt.json"), o.receipt, 4096, &receipt) {
		return proof{}, errors.New("client summary or view receipt did not verify")
	}
	if receipt.Cells < 1 || receipt.Cells > 4000 || receipt.Hours != o.hours || receipt.Rows != o.hours*receipt.Cells || receipt.Rows > maxRows ||
		client.Areas != receipt.Cells || client.Hours != o.hours || client.Rows != receipt.Rows || client.Both != receipt.Both {
		return proof{}, errors.New("unexpected release dimensions or counts")
	}
	reader, e := window.Open(filepath.Join(o.run, "view"), receipt.ID)
	if e != nil {
		return proof{}, errors.New("invalid isolated view")
	}
	seen, e := inspect(ctx, reader, client)
	if e != nil {
		return proof{}, e
	}

	// Do not open the private crosswalk or P0 files until the client artifact
	// agrees with a separate traversal of the entire view.
	var links research.Mapping
	if !readPinned(filepath.Join(o.run, "mapping.json"), receipt.Private, 8<<20, &links) ||
		links.View != receipt.ID || links.Dataset != o.dataset || len(links.Areas) != client.Areas || len(links.Hours) != o.hours {
		return proof{}, errors.New("invalid private mapping")
	}
	dataset, e := research.Verify(ctx, o.store, o.dataset)
	if e != nil || dataset.Cells != client.Areas || o.from > dataset.Hours-o.hours {
		return proof{}, errors.New("source panel unavailable, changed or outside requested interval")
	}
	root := filepath.Join(o.store, "research", o.dataset)
	first, end, e := seen.compare(ctx, root, dataset, links, o.from)
	if e != nil {
		return proof{}, e
	}
	return proof{
		Schema: "civic-reconciliation/v1", Status: "verified",
		Dataset: o.dataset, Receipt: o.receipt, View: receipt.ID, Mapping: receipt.Private,
		Summary: o.pin, Measurements: client.Measurements, From: o.from, Hours: o.hours, Areas: client.Areas,
		Rows: client.Rows, Both: client.Both, Start: first, End: end,
	}, nil
}

func main() {
	var o options
	flag.StringVar(&o.store, "store", "", "private P0 store")
	flag.StringVar(&o.dataset, "dataset-sha256", "", "pinned P0 dataset")
	flag.StringVar(&o.run, "run", "", "operator directory created by civic-isolate")
	flag.StringVar(&o.receipt, "receipt-sha256", "", "pinned SHA-256 of receipt.json")
	flag.StringVar(&o.summary, "summary", "", "completed client summary file")
	flag.StringVar(&o.pin, "summary-sha256", "", "pinned SHA-256 of exact summary bytes")
	flag.IntVar(&o.from, "from", -1, "first source hour ordinal, inclusive")
	flag.IntVar(&o.hours, "hours", 0, "number of released hours")
	flag.Parse()
	if flag.NArg() != 0 || o.run == "" || o.store == "" || o.summary == "" {
		flag.Usage()
		os.Exit(2)
	}
	result, e := verify(context.Background(), o)
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	if json.NewEncoder(os.Stdout).Encode(result) != nil {
		os.Exit(1)
	}
}
