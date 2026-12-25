// Command civic-inventory reconciles a frozen portal sweep, reviewed packs and
// optional ad hoc stores. It reads local receipts only and never exports cells.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/packs"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

type key struct {
	Portal    string `json:"portal"`
	DatasetID string `json:"dataset_id"`
}

type source struct {
	rtID   string
	rtInfo *portals.RTInfo
	key
	Status    string   `json:"scan_status"`
	Title     string   `json:"title,omitempty"`
	URL       string   `json:"url,omitempty"`
	CaptureID string   `json:"scan_capture_id,omitempty"`
	Reviewed  bool     `json:"reviewed_pack,omitempty"`
	Snapshots []string `json:"snapshot_ids,omitempty"`
	Pages     []string `json:"audit_capture_ids,omitempty"`
	Tables    []string `json:"table_ids,omitempty"`
}

func (s source) hasRows() bool {
	return s.Status == "sampled" || len(s.Snapshots)+len(s.Pages)+len(s.Tables) > 0
}

type issue struct {
	key
	Title      string `json:"title"`
	URL        string `json:"url"`
	DataURL    string `json:"data_url"`
	ResourceID string `json:"resource_id,omitempty"`
	CheckedAt  string `json:"checked_at"`
	Code       string `json:"code"`
	Reason     string `json:"reason"`
	Attempts   int    `json:"attempts"`
	LastCode   string `json:"last_code"`
	LastCheck  string `json:"last_checked_at"`
	OtherRows  bool   `json:"rows_via_other_route"`
}

type counts struct {
	Known        int            `json:"known"`
	Catalogued   int            `json:"catalogued"`
	Probed       int            `json:"probed"`
	Sampled      int            `json:"sampled"`
	Empty        int            `json:"empty"`
	Blocked      int            `json:"blocked"`
	Metadata     int            `json:"metadata_only"`
	Territory    int            `json:"requires_territory"`
	Unscanned    int            `json:"unscanned"`
	External     int            `json:"outside_catalogues"`
	Reviewed     int            `json:"reviewed_pack"`
	WithRows     int            `json:"with_rows"`
	WithoutRows  int            `json:"without_rows"`
	WithoutValid int            `json:"without_rows_or_valid_empty"`
	BlockedCodes map[string]int `json:"blocked_by_code"`
	Reasons      map[string]int `json:"blocked_by_reason"`
}

func (c *counts) add(s source, reason issue) {
	if c.BlockedCodes == nil {
		c.BlockedCodes, c.Reasons = map[string]int{}, map[string]int{}
	}
	c.Known++
	if s.Status != "outside_catalogues" {
		c.Catalogued++
	}
	switch s.Status {
	case "sampled":
		c.Probed++
		c.Sampled++
	case "empty":
		c.Probed++
		c.Empty++
	case "blocked":
		c.Probed++
		c.Blocked++
		c.BlockedCodes[reason.Code]++
		c.Reasons[reason.Reason]++
	case "metadata_only":
		c.Metadata++
	case "requires_territory":
		c.Territory++
	case "unscanned":
		c.Unscanned++
	case "outside_catalogues":
		c.External++
	}
	if s.Reviewed {
		c.Reviewed++
	}
	if s.hasRows() {
		c.WithRows++
	} else {
		c.WithoutRows++
		if s.Status != "empty" {
			c.WithoutValid++
		}
	}
}

type report struct {
	Combined     *portalcatalog.Receipt `json:"combined_catalog,omitempty"`
	CatalogID    string                 `json:"catalog_id"`
	CensusHash   string                 `json:"census_sha256"`
	Supported    []string               `json:"supported_portals"`
	Totals       counts                 `json:"totals"`
	ByPortal     map[string]*counts     `json:"by_portal"`
	PackStore    bool                   `json:"packs_store_checked"`
	Pins         int                    `json:"configured_pins"`
	VerifiedPins int                    `json:"verified_pins"`
	AuditFiles   int                    `json:"audit_page_files"`
	AuditPages   int                    `json:"distinct_audit_pages"`
	Grouped      int                    `json:"grouped_audit_pages"`
	AuditTables  int                    `json:"distinct_audit_tables"`
	Blocked      []issue                `json:"blocked"`
	Empty        []issue                `json:"empty"`
	WithRows     []*source              `json:"with_rows"`
	WithoutRows  []*source              `json:"without_rows"`
	Note         string                 `json:"note"`
}

type inventory struct {
	entries   map[key]portalcatalog.Entry
	locations map[string]string
	report
	items   map[key]*source
	issues  map[key]issue
	audited map[string]bool
}

func (v *inventory) get(k key) *source {
	if v.items[k] == nil {
		v.items[k] = &source{key: k, Status: "outside_catalogues"}
	}
	return v.items[k]
}

// A selected empty page can precede failures on alternative resources.
// A blocked entry has no successful page, so cite the last observation.
func diagnosis(e portalcatalog.Entry) issue {
	last := e.Attempts[len(e.Attempts)-1]
	a := last
	if e.Status == "empty" {
		for _, attempt := range e.Attempts {
			if attempt.CaptureID == e.CaptureID {
				a = attempt
			}
		}
	}
	// Only include fixed adapter diagnostics. Free text from a journal might
	// include publisher content or a value from a rejected row.
	reason := a.Code
	switch a.Detail {
	case "malformed CSV or inconsistent column count", "expected 2 to 512 CSV fields",
		"blank or repeated field name", "invalid or unsuccessful CKAN response",
		"portal response exceeds download budget", "CSV exceeds the row or cell budget",
		"ArcGIS service or layer not found", "portal could not find this dataset or resource":
		reason = a.Detail
	case "publisher response: Found":
		reason = "HTTP 302 redirect was not followed."
	case "publisher response: Internal Server Error":
		reason = "Publisher returned HTTP 500."
	}
	if a.Code == "empty" {
		reason = "The selected resource returned a valid page with zero rows."
	}
	return issue{key: key{e.Portal, e.DatasetID}, Title: e.Title, URL: e.URL, DataURL: a.URLs[0], ResourceID: a.Request.ResourceID,
		CheckedAt: a.CheckedAt, Code: a.Code, Reason: reason, Attempts: len(e.Attempts), LastCode: last.Code, LastCheck: last.CheckedAt}
}

func reconcile(census []portals.Seed, entries []portalcatalog.Entry) (*inventory, error) {
	v := &inventory{entries: map[key]portalcatalog.Entry{}, locations: map[string]string{}, items: map[key]*source{}, issues: map[key]issue{}, audited: map[string]bool{}}
	v.ByPortal = map[string]*counts{}
	v.Blocked, v.Empty = []issue{}, []issue{}
	v.WithRows, v.WithoutRows = []*source{}, []*source{}
	v.Note = "One key per publisher and upstream ID. The scan status is historical. Row evidence requires a nonempty replay or verified data snapshot in the supplied stores. An empty page is valid but has no rows. Grouped pages and pack metadata alone do not establish row coverage."
	directory, err := portals.List("", struct{}{})
	if err != nil {
		return nil, err
	}
	for _, p := range directory.Portals {
		v.Supported = append(v.Supported, p.ID)
		v.ByPortal[p.ID] = &counts{}
	}
	slices.Sort(v.Supported)
	for _, e := range census {
		// The later Socrata census replaces this slice, including any removals.
		if e.Portal == "generalitat" {
			continue
		}
		k := key{e.Portal, e.DatasetID}
		if v.items[k] != nil || v.ByPortal[k.Portal] == nil || k.DatasetID == "" {
			return nil, fmt.Errorf("unknown or duplicate census identity")
		}
		status := "unscanned"
		switch e.Route {
		case "metadata":
			status = "metadata_only"
		case "select_territory":
			status = "requires_territory"
		}
		v.items[k] = &source{key: k, Title: e.Title, URL: e.URL, Status: status}
	}
	for _, e := range entries {
		k := key{e.Portal, e.DatasetID}
		s := v.items[k]
		if s == nil && k.Portal == "generalitat" {
			s = &source{key: k, Status: "unscanned"}
			v.items[k] = s
		}
		if s == nil || s.Status != "unscanned" || len(e.Attempts) == 0 {
			return nil, fmt.Errorf("unmatched or duplicate scan identity %s/%s", k.Portal, k.DatasetID)
		}
		v.entries[k] = e
		s.Title, s.URL, s.Status, s.CaptureID = e.Title, e.URL, e.Status, e.CaptureID
		if e.Status == "blocked" || e.Status == "empty" {
			v.issues[k] = diagnosis(e)
		}
	}
	return v, nil
}

// Metadata-only and territory-dependent IDs sit outside the probe receipt.
// Check the original census too when the audit includes a checksum manifest.
func checkManifest(from string, census, receipt []byte) error {
	f, err := os.Open(filepath.Join(from, "SHA256SUMS"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	expected := map[string]string{"input/catalog.json": snapshot.Hash(census), "receipt.json": snapshot.Hash(receipt)}
	s := bufio.NewScanner(f)
	for s.Scan() {
		digest, file, ok := strings.Cut(s.Text(), "  ")
		file = strings.TrimPrefix(file, "./")
		if want, tracked := expected[file]; ok && tracked {
			if digest != want {
				return fmt.Errorf("checksum mismatch for %s", file)
			}
			delete(expected, file)
		}
	}
	if err := s.Err(); err != nil {
		return err
	}
	if len(expected) != 0 {
		return fmt.Errorf("missing census or receipt checksum")
	}
	return nil
}

// Rebuilding the index binds each successful capture to its original digest,
// request and seed. Failures are checked against the route but never retried.
func scan(ctx context.Context, from string) (*inventory, error) {
	input := filepath.Join(from, "input")
	b, err := os.ReadFile(filepath.Join(input, "catalog.json"))
	if err != nil {
		return nil, err
	}
	var census []portals.Seed
	if err = json.Unmarshal(b, &census); err != nil {
		return nil, err
	}
	r, err := os.ReadFile(filepath.Join(from, "receipt.json"))
	if err != nil {
		return nil, err
	}
	if err := checkManifest(from, b, r); err != nil {
		return nil, err
	}
	var receipt portalcatalog.Receipt
	if err = json.Unmarshal(r, &receipt); err != nil {
		return nil, err
	}
	seeds, err := portals.LoadSeeds(input, input)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(filepath.Join(from, "journal.ndjson"))
	if err != nil {
		return nil, err
	}
	journal, err := portalcatalog.ReadAttempts(f, seeds)
	f.Close()
	if err != nil {
		return nil, err
	}
	index, err := portalcatalog.Build(ctx, filepath.Join(from, "store"), seeds, journal)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(index)
	if err != nil || snapshot.Hash(raw) != receipt.CatalogID || !reflect.DeepEqual(index.Stats, receipt.Stats) {
		return nil, fmt.Errorf("replayed catalogue differs from its receipt")
	}
	v, err := reconcile(census, index.Entries)
	if err != nil {
		return nil, err
	}
	for _, e := range index.Entries {
		if e.CaptureID != "" {
			v.locations[e.CaptureID] = filepath.Join(from, "store")
		}
	}
	v.CatalogID, v.CensusHash = receipt.CatalogID, snapshot.Hash(b)
	return v, nil
}

var sodaSource = regexp.MustCompile(`^/(?:api/views|resource)/([a-z0-9]{4}-[a-z0-9]{4})(?:[./]|$)`)

// Normalize city-specific aliases and edition keys using upstream identities.
func upstream(id, raw string) (key, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || id == "" {
		return key{}, fmt.Errorf("invalid source identity")
	}
	switch u.Hostname() {
	case "analisi.transparenciacatalunya.cat":
		m := sodaSource.FindStringSubmatch(u.Path)
		if m == nil {
			return key{}, fmt.Errorf("unrecognized Socrata distribution for %s", id)
		}
		return key{"generalitat", m[1]}, nil
	case "opendata-ajuntament.barcelona.cat":
		return key{"barcelona", strings.TrimSuffix(id, "-converted-geojson")}, nil
	case "power.larc.nasa.gov":
		if u.Path == "/api/temporal/hourly/point" {
			return key{"nasa", "power-hourly"}, nil
		}
	}
	return key{u.Hostname(), id}, nil
}

func (v *inventory) addPacks(ctx context.Context, root string) error {
	library, err := packs.Library("")
	if err != nil {
		return err
	}
	type pin struct{ dataset, url, sha string }
	verified := map[pin][]snapshot.Snapshot{}
	if root != "" {
		v.PackStore = true
		if st, err := os.Stat(root); err != nil || !st.IsDir() {
			return fmt.Errorf("invalid pack store")
		}
		store, err := snapshot.List(root)
		if err != nil {
			return err
		}
		for _, s := range store {
			if err := ctx.Err(); err != nil {
				return err
			}
			m, _, err := snapshot.LoadIndex(root, s.ID)
			if err != nil {
				return err
			}
			k := pin{m.DatasetID, m.Input.URL, m.Input.SHA256}
			verified[k] = append(verified[k], s)
		}
	}
	for _, city := range library {
		for _, s := range city.Sources {
			k, err := upstream(s.DatasetID, s.Input.URL)
			if err != nil {
				return err
			}
			e := v.get(k)
			e.Reviewed = true
			if e.URL == "" {
				e.URL = s.Input.Catalogue
			}
			v.Pins++
			saved := verified[pin{s.DatasetID, s.Input.URL, s.Input.SHA256}]
			if len(saved) > 0 {
				v.VerifiedPins++
			}
			for _, p := range saved {
				m := p.Source
				if m.Counts.Rows > 0 && !m.Input.Synthetic && m.Parser != "native-ckan/v1" && m.Parser != "native-socrata/v1" && !slices.Contains(e.Snapshots, p.ID) {
					e.Snapshots = append(e.Snapshots, p.ID)
				}
			}
		}
	}
	return nil
}

// An Idescat leaf has one additional path component for the territory.
func pageKey(q portals.Request) key {
	id := q.DatasetID
	if q.Portal == "idescat" && strings.Count(id, "/") == 3 {
		id = id[:strings.LastIndexByte(id, '/')]
	}
	return key{q.Portal, id}
}

func (v *inventory) audit(ctx context.Context, root string) error {
	found := false
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		parent := filepath.Dir(path)
		store := filepath.Dir(parent)
		switch filepath.Base(parent) {
		case "portal-pages":
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".json") {
				return nil
			}
			id := strings.TrimSuffix(d.Name(), ".json")
			p, err := portals.Replay(ctx, store, portals.Lookup{ID: id})
			if err != nil {
				return err
			}
			found = true
			v.AuditFiles++
			if v.audited[id] {
				return nil
			}
			v.audited[id] = true
			v.AuditPages++
			if p.Request.GroupBy != "" {
				v.Grouped++
				return nil
			}
			if len(p.Rows) > 0 {
				k := pageKey(p.Request)
				if _, ok := v.items[k]; !ok && len(p.Datasets) == 1 && k.Portal != "idescat" {
					k.DatasetID = p.Datasets[0].ID
				}
				s := v.get(k)
				v.locations[id] = store
				s.Pages = append(s.Pages, id)
				if p.Realtime != nil && preferRT(s.rtInfo, p.Realtime) {
					s.rtID, s.rtInfo = id, p.Realtime
				}
			}
		case "portal-tables":
			if !d.IsDir() || !snapshot.DigestPattern.MatchString(d.Name()) {
				return nil
			}
			id := d.Name()
			p, err := portaljoin.Profile(ctx, store, portaljoin.ProfileRequest{TableID: id})
			if err != nil {
				return err
			}
			found = true
			if v.audited[id] {
				return filepath.SkipDir
			}
			v.audited[id] = true
			v.AuditTables++
			pin := p.Scope.Table.Pin
			k, err := upstream(pin.DatasetID, pin.URL)
			if err != nil {
				return err
			}
			s := v.get(k)
			s.Tables = append(s.Tables, id)
			return filepath.SkipDir
		}
		return nil
	})
	if err == nil && !found {
		return fmt.Errorf("no portal pages or tables found in audit %s", root)
	}
	return err
}

func (v *inventory) finish() report {
	var keys []key
	for k := range v.items {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b key) int {
		if a.Portal != b.Portal {
			return strings.Compare(a.Portal, b.Portal)
		}
		return strings.Compare(a.DatasetID, b.DatasetID)
	})
	for _, k := range keys {
		s := v.items[k]
		slices.Sort(s.Snapshots)
		slices.Sort(s.Pages)
		slices.Sort(s.Tables)
		reason := v.issues[k]
		reason.OtherRows = s.hasRows()
		v.Totals.add(*s, reason)
		if per := v.ByPortal[k.Portal]; per != nil {
			per.add(*s, reason)
		}
		switch s.Status {
		case "blocked":
			v.Blocked = append(v.Blocked, reason)
		case "empty":
			v.Empty = append(v.Empty, reason)
		}
		if s.hasRows() {
			v.WithRows = append(v.WithRows, s)
		} else {
			v.WithoutRows = append(v.WithoutRows, s)
		}
	}
	return v.report
}

func run(ctx context.Context, args []string, out io.Writer) error {
	f := flag.NewFlagSet("civic-inventory", flag.ContinueOnError)
	from := f.String("from", "", "frozen civic-scan audit with input, journal, receipt and store")
	store := f.String("packs-store", "", "optional reviewed snapshot store to verify")
	discovery := f.String("discovery", "", "additional verified publisher manifests, probe journals and store from civic-discover")
	indexStore := f.String("index-store", "", "install a unified searchable catalogue and selected replay pages in this store")
	var audits []string
	f.Func("portal-audit", "additional local tree containing portal pages or tables (repeatable)", func(s string) error { audits = append(audits, s); return nil })
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || *from == "" {
		return fmt.Errorf("provide -from with the local catalogue audit path")
	}
	v, err := scan(ctx, *from)
	if err != nil {
		return err
	}
	if *discovery != "" {
		if err = v.expand(ctx, *discovery); err != nil {
			return err
		}
	}
	if err = v.addPacks(ctx, *store); err != nil {
		return err
	}
	for _, root := range audits {
		if err = v.audit(ctx, root); err != nil {
			return err
		}
	}
	r := v.finish()
	if *indexStore != "" {
		receipt, err := v.install(ctx, *indexStore, r)
		if err != nil {
			return err
		}
		r.Combined = &receipt
	}
	return json.NewEncoder(out).Encode(r)
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
