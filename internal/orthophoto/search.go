package orthophoto

import (
	"cmp"
	"context"
	"encoding/xml"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type Catalog struct {
	URL        string `json:"url"`
	SHA256     string `json:"sha256,omitempty"`
	AccessDate string `json:"access_date,omitempty"`
}
type Result struct {
	Period
	Coverage Coverage `json:"coverage"`
	Probe    *Catalog `json:"probe,omitempty"`
}
type Page struct {
	Area
	Catalog   Catalog  `json:"capabilities"`
	RecordURL string   `json:"record_url"`
	Terms     string   `json:"terms"`
	Total     int      `json:"total"`
	Rows      []Result `json:"rows"`
	Next      *int     `json:"next_offset,omitempty"`
	DryRun    bool     `json:"dry_run,omitempty"`
	Note      string   `json:"note"`
}

// Read only named, dated, visible-spectrum WMS layers. No links or
// alternative endpoint addresses from the XML are used for acquisition.
func parseCatalog(b []byte, crs string) ([]Period, error) {
	bad := fail("source_changed", "expected ICGC WMS 1.3.0 Ortofoto Territorial layers")
	d := xml.NewDecoder(strings.NewReader(string(b)))
	type named struct {
		Name  string `xml:"Name"`
		Items []struct {
			Name string `xml:"Name"`
		} `xml:"Layer"`
	}
	var cap struct {
		XMLName xml.Name `xml:"WMS_Capabilities"`
		Version string   `xml:"version,attr"`
		Root    struct {
			Name   string   `xml:"Name"`
			CRS    []string `xml:"CRS"`
			Groups []named  `xml:"Layer"`
		} `xml:"Capability>Layer"`
	}
	if d.Decode(&cap) != nil || cap.Version != "1.3.0" || cap.Root.Name != "icgc_orto_territorial" || !slices.Contains(cap.Root.CRS, crs) {
		return nil, bad
	}
	var rows []Period
	seen := map[string]bool{}
	for _, g := range cap.Root.Groups {
		p, ok := parseLayer(g.Name)
		if !ok {
			continue
		}
		if seen[p.Layer] {
			return nil, bad
		}
		seen[p.Layer] = true
		rows = append(rows, p)
		for _, detail := range g.Items {
			child, ok := parseLayer(detail.Name)
			if !ok {
				continue
			}
			if seen[child.Layer] || child.Start < p.Start || child.End > p.End {
				return nil, bad
			}
			seen[child.Layer] = true
			rows = append(rows, child)
		}
	}
	if len(rows) == 0 || len(rows) > 512 {
		return nil, bad
	}
	slices.SortFunc(rows, func(a, b Period) int {
		return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(a.Resolution, b.Resolution), cmp.Compare(a.Layer, b.Layer))
	})
	return rows, nil
}
func (e engine) catalog(ctx context.Context, root, day, crs string) (Catalog, []Period, error) {
	var periods []Period
	sha, err := e.cached(ctx, root, day, capabilities, maxCapabilities, func(b []byte) error {
		var err error
		periods, err = parseCatalog(b, crs)
		return err
	})
	return Catalog{capabilities, sha, day}, periods, err
}
func (e engine) search(ctx context.Context, root string, q Search) (Page, error) {
	if err := q.Area.validate(); err != nil {
		return Page{}, err
	}
	if q.Limit == 0 {
		q.Limit = maxImages
	}
	if q.Limit < 1 || q.Limit > maxImages || q.Offset < 0 || q.Offset > 10000 || len(q.Years) > 12 || q.Years != nil && len(q.Years) == 0 {
		return Page{}, invalid("use 1 to 12 target years, limit 1 to 6 and offset 0 to 10000")
	}
	for i, y := range q.Years {
		if y < 1945 || y > 2099 || slices.Contains(q.Years[:i], y) {
			return Page{}, invalid("expected distinct years in 1945 to 2099")
		}
	}
	out := Page{Area: q.Area, Rows: []Result{}, Catalog: Catalog{URL: capabilities}, Terms: terms, RecordURL: description, DryRun: q.DryRun,
		Note: "Total counts candidate layers before probing. Coverage describes the returned area at preview resolution only. A period mosaic does not assign individual pixels to a year. Restricted layers were not fetched."}
	if q.DryRun {
		return out, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	day := e.day()
	catalog, periods, err := e.catalog(ctx, root, day, q.CRS)
	if err != nil {
		return Page{}, err
	}
	out.Catalog = catalog
	for _, p := range periods {
		if !q.Details && p.Resolution != "" {
			continue
		}
		if len(q.Years) > 0 && !slices.ContainsFunc(q.Years, func(y int) bool { return y >= p.Start && y <= p.End }) {
			continue
		}
		out.Total++
		if out.Total <= q.Offset || len(out.Rows) >= q.Limit {
			continue
		}
		r := Result{Period: p, Coverage: Coverage{Status: "restricted"}}
		if p.reviewed() {
			u := q.mapURL(p.Layer, probeSize, probeSize, true)
			digest, err := e.cached(ctx, root, day, u, maxProbe, func(b []byte) error {
				var err error
				r.Coverage, err = inspectPNG(b)
				return err
			})
			if err != nil {
				return Page{}, err
			}
			r.Probe = &Catalog{u, digest, day}
		}
		out.Rows = append(out.Rows, r)
	}
	if n := q.Offset + len(out.Rows); n < out.Total {
		out.Next = &n
	}
	return out, nil
}

func (e engine) capture(ctx context.Context, root string, q Request) (Receipt, error) {
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	p, err := q.Frame.validate()
	if err != nil {
		return Receipt{}, err
	}
	if q.DryRun {
		r := preview(q.Frame, p)
		r.DryRun = true
		return r, nil
	}
	u := q.url()
	if !q.Refresh {
		id, err := readLocal(root, snapshot.Hash([]byte(u))+".ref", 64)
		if err == nil {
			r, _, err := load(ctx, root, string(id))
			if err != nil {
				return Receipt{}, err
			}
			if r.URL != u {
				return Receipt{}, changed
			}
			return r, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return Receipt{}, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	day := e.day()
	_, periods, err := e.catalog(ctx, root, day, q.CRS)
	if err != nil {
		return Receipt{}, err
	}
	if !slices.Contains(periods, p) {
		return Receipt{}, invalid("layer not listed for that epoch, use search_orthophotos and supply its epoch and layer")
	}
	b, err := e.read(ctx, u, maxJPEG)
	if err != nil {
		return Receipt{}, err
	}
	if len(b) > maxJPEG {
		return Receipt{}, fail("budget_exceeded", "JPEG exceeds download budget")
	}
	return install(ctx, root, manifest{schema, q.Frame, "icgc_wms", day, snapshot.Hash(b)}, b)
}
