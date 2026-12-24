package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

type report struct {
	Version           string                     `json:"version"`
	TerritoryTableIDs []string                   `json:"territory_table_ids"`
	DistrictTableID   string                     `json:"district_table_id,omitempty"`
	Timezone          string                     `json:"timezone"`
	Datasets          []portaljoin.HistoryResult `json:"datasets"`
}

func readJournal(r io.Reader, ids []string) (map[string][]observation, error) {
	known := map[string]bool{}
	for _, id := range ids {
		if known[id] {
			return nil, fmt.Errorf("duplicate base sample")
		}
		known[id] = true
	}
	pages := map[string][]observation{}
	scan := bufio.NewScanner(r)
	for i := 1; scan.Scan(); i++ {
		var o observation
		dec := json.NewDecoder(bytes.NewReader(scan.Bytes()))
		dec.DisallowUnknownFields()
		if !tabular.UniqueJSON(scan.Bytes()) || dec.Decode(&o) != nil || o.Error != "" || !known[o.Base] || len(pages[o.Base]) >= 24 {
			return nil, fmt.Errorf("invalid history journal entry %d", i)
		}
		pages[o.Base] = append(pages[o.Base], o)
	}
	if err := scan.Err(); err != nil {
		return nil, err
	}
	if len(pages) != len(ids) {
		return nil, fmt.Errorf("missing dataset pages")
	}
	return pages, nil
}
func analyze(ctx context.Context, store string, ids []string, journal, boundaries, district, timezone string, w io.Writer) error {
	f, err := os.Open(journal)
	if err != nil {
		return err
	}
	pages, err := readJournal(f, ids)
	f.Close()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(boundaries)
	if err != nil {
		return err
	}
	var towns []string
	if json.Unmarshal(data, &towns) != nil {
		return fmt.Errorf("provide a JSON list of boundary table IDs")
	}
	t, err := portaljoin.LoadTerritories(ctx, store, towns)
	if err != nil {
		return err
	}
	var d *portaljoin.Districts
	if district != "" {
		d, err = portaljoin.LoadDistricts(ctx, store, district)
		if err != nil {
			return err
		}
	}
	out := report{Version: "portal-history-report/v1", Timezone: timezone, TerritoryTableIDs: towns, DistrictTableID: district}
	seen := map[string]bool{}
	for _, id := range ids {
		group := pages[id]
		var receipts []portals.HistoryPage
		for _, o := range group {
			receipts = append(receipts, o.Page)
		}
		h, err := portals.InstallHistory(ctx, store, id, receipts)
		if err != nil {
			return fmt.Errorf("history for %s: %w", group[0].Dataset, err)
		}
		for _, o := range group {
			if h.Base.Portal != o.Portal || h.Base.Request.DatasetID != o.Dataset {
				return fmt.Errorf("history for %s has a mismatched publisher", o.Dataset)
			}
		}
		key := h.Base.Portal + "/" + h.Base.Request.DatasetID
		if seen[key] {
			return fmt.Errorf("duplicate dataset %s", key)
		}
		seen[key] = true
		result, err := portaljoin.HistoryCoverage(ctx, h, t, d, timezone)
		if err != nil {
			return fmt.Errorf("coverage for %s: %w", key, err)
		}
		out.Datasets = append(out.Datasets, result)
	}
	return json.NewEncoder(w).Encode(out)
}
func view(file string, w io.Writer) error {
	if strings.TrimSpace(file) == "" {
		return fmt.Errorf("provide a history report")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	return renderViewer(w, data)
}
