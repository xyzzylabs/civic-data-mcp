// Command civic-idescat captures Idescat tables and compares verified cubes.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

type receipt struct {
	DatasetID string `json:"dataset_id"`
	CaptureID string `json:"capture_id"`
}
type partner struct {
	DatasetID string `json:"dataset_id"`
	HistoryID string `json:"history_id"`
}
type pair struct {
	Left        string `json:"left"`
	Right       string `json:"right"`
	Temporal    int    `json:"temporal"`
	Territorial int    `json:"territorial"`
	Combined    int    `json:"combined"`
	Years       int    `json:"years"`
}
type cross struct {
	DatasetID string `json:"dataset_id"`
	PartnerID string `json:"partner_id"`
	Pairs     int    `json:"pairs"`
	Years     int    `json:"years"`
}
type report struct {
	Version    string                    `json:"version"`
	Boundaries []string                  `json:"territory_table_ids,omitempty"`
	Partners   []partner                 `json:"partners,omitempty"`
	Tables     []portaljoin.CubeCoverage `json:"tables"`
	Pairs      []pair                    `json:"pairs"`
	Cross      []cross                   `json:"cross_portal"`
}

var idPattern = regexp.MustCompile("^[a-z][a-z0-9_]{0,31}/[0-9]{1,12}/[0-9]{1,12}$")

func cohort(data string) ([]string, error) {
	ids := strings.Fields(data)
	if len(ids) < 1 || len(ids) > 256 {
		return nil, fmt.Errorf("provide 1 to 256 table IDs")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !idPattern.MatchString(id) || seen[id] {
			return nil, fmt.Errorf("expected distinct three-part table IDs")
		}
		seen[id] = true
	}
	return ids, nil
}
func read(path string, dst any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !tabular.UniqueJSON(data) {
		return fmt.Errorf("invalid JSON in %s", path)
	}
	return json.Unmarshal(data, dst)
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	store := flag.String("store", "", "local portal store")
	list := flag.String("cohort", "", "text file of three-part table IDs")
	preference := flag.String("prefer-municipality", "", "optional six-digit code, allowing coarser divisions")
	online := flag.Bool("online", false, "allow public Idescat reads and save a journal")
	journal := flag.String("analyze", "", "replay a capture journal offline")
	boundaries := flag.String("boundaries", "", "optional ordered array of verified municipality table IDs")
	partners := flag.String("partners", "", "optional array of history_id and dataset_id pairs")
	flag.Parse()
	if *store == "" || *list == "" || flag.NArg() != 0 || *journal != "" && (*online || *preference != "") || (*partners == "") != (*boundaries == "") || *journal == "" && *partners != "" {
		return fmt.Errorf("use -store and -cohort, then -online or -analyze, optionally with both -boundaries and -partners during replay")
	}
	b, err := os.ReadFile(*list)
	if err != nil {
		return err
	}
	ids, err := cohort(string(b))
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if *journal != "" {
		var captures []receipt
		if err := read(*journal, &captures); err != nil {
			return err
		}
		var areas []string
		var extra []partner
		if *partners != "" {
			if err := read(*boundaries, &areas); err != nil {
				return err
			}
			if err := read(*partners, &extra); err != nil {
				return err
			}
			if len(areas) == 0 || len(extra) == 0 || len(extra) > 16 {
				return fmt.Errorf("provide verified boundaries and 1 to 16 partners")
			}
		}
		return analyze(ctx, os.Stdout, *store, ids, captures, areas, extra)
	}
	engine := new(portals.Engine)
	var captures []receipt
	enc := json.NewEncoder(os.Stdout)
	for i, id := range ids {
		q := portals.Request{Portal: "idescat", DatasetID: id, PreferredMunicipality: *preference, Limit: 20}
		if !*online {
			if err := enc.Encode(q); err != nil {
				return err
			}
			continue
		}
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(1500 * time.Millisecond):
			}
		}
		page, err := engine.Capture(ctx, *store, q)
		if err != nil {
			return fmt.Errorf("capture %s: %w", id, err)
		}
		captures = append(captures, receipt{id, page.CaptureID})
	}
	if *online {
		return enc.Encode(captures)
	}
	return nil
}

func analyze(ctx context.Context, w io.Writer, store string, ids []string, captures []receipt, areas []string, extra []partner) error {
	if len(captures) != len(ids) {
		return fmt.Errorf("incomplete journal")
	}
	out := report{Version: "idescat-audit/v1", Boundaries: areas, Partners: extra, Pairs: []pair{}, Cross: []cross{}}
	var index *portaljoin.Territories
	if len(extra) > 0 {
		var err error
		index, err = portaljoin.LoadTerritories(ctx, store, areas)
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, p := range extra {
			if seen[p.HistoryID] || p.DatasetID == "" || p.HistoryID == "" {
				return fmt.Errorf("invalid or repeated partner")
			}
			seen[p.HistoryID] = true
		}
	}
	prepared := make([]*portaljoin.PreparedCube, 0, len(ids))
	for i, r := range captures {
		if r.DatasetID != ids[i] {
			return fmt.Errorf("journal differs from ordered cohort")
		}
		cube, err := portaljoin.PrepareIdescat(ctx, store, r.CaptureID)
		if err != nil {
			return fmt.Errorf("prepare %s: %w", r.DatasetID, err)
		}
		v := cube.Coverage()
		if v.DatasetID != r.DatasetID {
			return fmt.Errorf("capture does not match %s", r.DatasetID)
		}
		out.Tables = append(out.Tables, v)
		prepared = append(prepared, cube)
		if v.Selection.Division != "mun" {
			continue
		}
		for _, p := range extra {
			req := portaljoin.Request{Left: portaljoin.Input{FullCube: true, CaptureIDs: []string{r.CaptureID}}, Right: portaljoin.Input{SampleID: p.HistoryID}, TerritoryTableIDs: areas, SameMunicipality: true, Grain: "year", Limit: 1}
			res, err := index.Join(ctx, store, req)
			if err != nil {
				return fmt.Errorf("join %s and %s: %w", r.DatasetID, p.DatasetID, err)
			}
			if res.Right.Scope.History == nil || res.Right.Scope.DatasetID != p.DatasetID {
				return fmt.Errorf("incorrect history for %s", p.DatasetID)
			}
			out.Cross = append(out.Cross, cross{r.DatasetID, p.DatasetID, res.TotalPairs, *res.MatchedBuckets})
		}
	}
	for i, l := range prepared {
		for _, r := range prepared[i+1:] {
			plan, err := l.Compare(ctx, r)
			if err != nil {
				return err
			}
			hit := pair{Left: plan.Left.DatasetID, Right: plan.Right.DatasetID, Temporal: plan.Temporal.Pairs}
			if plan.Combined != nil {
				hit.Territorial = plan.Territorial.Pairs
				hit.Combined = plan.Combined.Pairs
				hit.Years = plan.Combined.Years
			}
			out.Pairs = append(out.Pairs, hit)
		}
	}
	return json.NewEncoder(w).Encode(out)
}
