package portals

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/publichttp"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	version     = "portal-page/v1"
	maxResponse = 8 << 20
	maxBytes    = 24 << 20
	maxCalls    = 8
	maxOutput   = 512 << 10
)

type Provider struct {
	ID       string `json:"portal"`
	Name     string `json:"name"`
	API      string `json:"api"`
	Guidance string `json:"guidance"`
}
type Directory struct {
	Portals []Provider `json:"portals"`
}

var providers = []Provider{
	{"miteco", "Ministerio para la Transición Ecológica y el Reto Demográfico", "Precios Carburantes", "Current Catalonia station snapshot. Use filters.municipality for a town."},
	{"sepe", "Servicio Público de Empleo Estatal", "Municipal CSV", "Spain 2025. Filter by month (YYYY-MM) and municipality_code (five digits)."},
	{"ine", "Instituto Nacional de Estadística", "Tempus JSON", "Selected Catalonia tables. filters.nult selects 1 to 12 recent observations per series."},
	{"ree", "Red Eléctrica", "REData", "Selected Catalonia widgets. Use filters.year for monthly data. Default 2025."},
	{"fgc", "Ferrocarrils de la Generalitat de Catalunya", "Explore v2.1 + GTFS-RT", "See list_gtfs_rt for live feed aliases. Other tables use published field names."},
	{"occitanie", "Région Occitanie", "Explore v2.1", "French regional datasets. Use a dataset_id and published field names."},
	{"sncf", "SNCF", "Explore v2.1", "French rail data. Use a dataset_id and published field names."},
	{"renfe", "Renfe", "CKAN + GTFS-RT", "Choose a package and resource or use an alias from list_gtfs_rt."},
	{"cnmc", "CNMC Data", "CKAN", "Choose a package and a specific resource."},
	{"valencia", "Ajuntament de València", "CKAN", "Choose a package and a specific resource."},
	{"barcelona", "Open Data BCN", "CKAN", "Choose a package and a specific resource."},
	{"port", "Port de Barcelona", "CKAN", "Choose a package and a resource. Prefer an active DataStore."},
	{"generalitat", "Generalitat de Catalunya", "Socrata", "Use the four-by-four dataset ID and published field names."},
	{"aoc", "Consorci AOC", "CKAN", "Choose a package and a specific resource."},
	{"reus", "Ajuntament de Reus", "CKAN", "Allow five seconds between requests to the publisher."},
	{"girona", "Ajuntament de Girona", "CKAN", "Choose a supported file. Large and external downloads are unavailable."},
	{"idescat", "Idescat", "Tables v2", "Query a three-part table ID for automatic territory selection. Use filters.MUN for a strict municipality or preferred_municipality to allow broader areas."},
	{"diba", "Diputació de Barcelona", "DCAT, REST and files", "Inspect the advertised resources before requesting a page."},
}

func List(_ string, _ struct{}) (Directory, error) { return Directory{Portals: providers}, nil }
func Names() []any {
	var out []any
	for _, p := range providers {
		out = append(out, p.ID)
	}
	return out
}

var hosts = map[string][]string{
	"miteco":      {"energia.serviciosmin.gob.es"},
	"sepe":        {"sede.sepe.gob.es"},
	"ine":         {"servicios.ine.es"},
	"ree":         {"apidatos.ree.es"},
	"fgc":         {odsHosts["fgc"]},
	"occitanie":   {odsHosts["occitanie"]},
	"sncf":        {odsHosts["sncf"]},
	"valencia":    {"opendata.vlci.valencia.es", "geoportal.valencia.es", "mapas.valencia.es"},
	"renfe":       {"data.renfe.com", "gtfsrt.renfe.com"},
	"cnmc":        {"catalogodatos.cnmc.es"},
	"generalitat": {socrataHost},
	"barcelona":   {"opendata-ajuntament.barcelona.cat"},
	"aoc":         {"dadesobertes.seu-e.cat"},
	"reus":        {"opendata.reus.cat"},
	"port":        {"opendata.portdebarcelona.cat"},
	"girona":      {"terra.girona.cat", "cdn.girona.cat"},
	"idescat":     {"api.idescat.cat"},
	"diba":        {"dadesobertes.diba.cat", "do.diba.cat", "incendis.diba.cat", "media-do.diba.cat", "api.diba.cat", "gissrv.diba.cat", "opendata.diba.cat"},
}

func route(portal string) adapter {
	switch portal {
	case "miteco":
		return fuel
	case "sepe":
		return sepe
	case "ine", "ree":
		return national
	case "fgc", "occitanie", "sncf":
		return ods
	case "generalitat":
		return socrata
	case "barcelona", "port", "aoc", "reus", "girona", "renfe", "valencia", "cnmc":
		return ckan
	case "idescat":
		return idescat
	case "diba":
		return diba
	}
	return nil
}
func permitted(portal, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || !slices.Contains(hosts[portal], u.Host) || u.User != nil || u.Fragment != "" || u.Opaque != "" || u.RawPath != "" || strings.ContainsAny(u.Path, "\\\r\n") || len(raw) > 8192 {
		return false
	}
	if u.Host == "gtfsrt.renfe.com" {
		return portal == "renfe" && renfeEndpoint(raw)
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == ".." || part == "." {
			return false
		}
	}
	return true
}

var identifier = regexp.MustCompile("^[a-zA-Z0-9._/-]+$")

func validInput(s string) bool {
	return s != "" && len(s) <= 480 && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

func validate(op string, q *Request) error {
	if q.Limit == 0 {
		q.Limit = 5
	}
	bad := fail("invalid_request", "invalid portal, identifiers, filters or pagination for this operation")
	if q.PreferredMunicipality != "" && (op != "query" || q.Portal != "idescat" || strings.Count(q.DatasetID, "/") != 2 || !preferredCode.MatchString(q.PreferredMunicipality) || q.PreferredMunicipality == "999999" || q.PreferredMunicipality == "000000") {
		return bad
	}
	maxOffset := 10000
	if spec, ok := rtSpec(q.Portal, q.DatasetID); ok && op == "query" && q.ResourceID != spec.DatasetID {
		maxOffset = RTRowLimit
	}
	if route(q.Portal) == nil || q.Offset < 0 || q.Offset > maxOffset || q.Limit < 1 || q.Limit > 20 || len(q.Filters) > 6 || len(q.Columns) > 12 {
		return bad
	}
	for _, v := range []string{q.DatasetID, q.ResourceID} {
		if v != "" && (!identifier.MatchString(v) || len(v) > 160 || strings.Contains(v, "..") || strings.HasPrefix(v, "/") || strings.Contains(v, "/") && q.Portal != "idescat") {
			return bad
		}
	}
	if q.GroupBy != "" && (op != "query" || q.Portal != "generalitat" || len(q.Columns) != 0 || !sodaName.MatchString(q.GroupBy) || q.GroupBy == "civic_count") {
		return bad
	}
	if op == "search" {
		if q.DatasetID != "" || q.ResourceID != "" || q.Query != "" && (!validInput(q.Query) || strings.TrimSpace(q.Query) == "") {
			return bad
		}
	} else if q.Query != "" || q.DatasetID == "" || op != "query" && op != "describe" {
		return bad
	}
	if op != "query" && (len(q.Columns) > 0 || len(q.Filters) > 0) {
		return bad
	}
	for i, k := range q.Columns {
		if !validInput(k) || slices.Contains(q.Columns[:i], k) {
			return bad
		}
	}
	for k, v := range q.Filters {
		if !validInput(k) || v != "" && !validInput(v) {
			return bad
		}
	}
	return nil
}

type payload struct {
	Source
	Data []byte `json:"data"`
}
type reader func(context.Context, string) (payload, error)

func execute(ctx context.Context, op string, q Request, read reader) (Result, []payload, error) {
	if spec, ok := rtSpec(q.Portal, q.DatasetID); ok {
		q.DatasetID = spec.DatasetID
	}
	if err := validate(op, &q); err != nil {
		return Result{}, nil, err
	}
	var fetched []payload
	total := 0
	fetch := func(ctx context.Context, raw string) ([]byte, error) {
		if !permitted(q.Portal, raw) {
			return nil, fail("unsupported_endpoint", "unapproved portal endpoint")
		}
		if len(fetched) >= maxCalls {
			return nil, fail("budget_exceeded", "too many portal requests")
		}
		p, err := read(ctx, raw)
		if err != nil {
			return nil, err
		}
		if p.ResolvedURL != "" && !validFileLocation(ctx, raw, p.ResolvedURL) {
			return nil, fail("unsupported_endpoint", "unapproved file destination")
		}
		total += len(p.Data)
		if len(p.Data) > responseLimit(raw) || total > maxBytes {
			return nil, fail("budget_exceeded", "portal response budget exceeded")
		}
		fetched = append(fetched, p)
		return p.Data, nil
	}
	out, err := route(q.Portal)(ctx, op, q, fetch)
	if err != nil {
		return Result{}, nil, err
	}
	curated := (q.Portal == "ine" || q.Portal == "ree" || q.Portal == "sepe" || q.Portal == "miteco") && op != "query" && out.Mode == "curated_catalog"
	if (len(fetched) == 0 && !curated) || len(out.Rows) > q.Limit || len(out.Datasets) > q.Limit || out.More && len(out.Rows) == 0 && op == "query" {
		return Result{}, nil, fail("schema_changed", "inconsistent portal page")
	}
	if out.Realtime != nil {
		if len(fetched) == 0 {
			return Result{}, nil, fail("schema_changed", "missing realtime receipt")
		}
		if err := out.Realtime.at(fetched[len(fetched)-1].Source); err != nil {
			return Result{}, nil, err
		}
	}
	out.Version = version
	out.Request = q
	out.Portal = q.Portal
	if out.Datasets == nil {
		out.Datasets = []Dataset{}
	}
	for _, p := range fetched {
		out.Sources = append(out.Sources, p.Source)
	}
	if out.More && (out.Realtime != nil || q.Offset+q.Limit <= 10000) && (out.Mode != "ods_records" || q.Offset+2*q.Limit <= odsWindow) {
		out.NextOffset = count(q.Offset + q.Limit)
	}
	if b, err := json.Marshal(out); err != nil || len(b) > maxOutput {
		return Result{}, nil, fail("budget_exceeded", "portal page too large. Reduce the limit or select fewer columns")
	}
	return out, fetched, nil
}

type cacheItem struct {
	p  payload
	at time.Time
}
type Engine struct {
	mu       sync.Mutex
	cache    map[string]cacheItem
	nextReus time.Time
}

// This publisher signals an oversized cube with HTTP 416. Other portals
// retain the generic range error from the shared transport.
func readPortal(ctx context.Context, raw string, limit int64) ([]byte, error) {
	b, err := publichttp.ReadPortal(ctx, raw, limit)
	if publichttp.IsRangeRejected(err) {
		if u, parseErr := url.Parse(raw); parseErr == nil && u.Host == "api.idescat.cat" {
			return nil, fail("budget_exceeded", "Idescat exceeds the cell limit. Add dimension filters")
		}
	}
	return b, err
}

// A short bounded in-process cache avoids re-downloading catalogue and
// dimension metadata during an MCP session. The source date stays unchanged.
func (e *Engine) download(ctx context.Context, raw string) (payload, error) {
	e.mu.Lock()
	now := time.Now()
	for k, x := range e.cache {
		if now.Sub(x.at) > 2*time.Minute {
			delete(e.cache, k)
		}
	}
	if x, ok := e.cache[raw]; ok && !realTimeURL(raw) {
		e.mu.Unlock()
		return x.p, nil
	}
	u, _ := url.Parse(raw)
	var wait time.Duration
	if u.Host == "opendata.reus.cat" {
		wait = max(0, e.nextReus.Sub(now))
		e.nextReus = now.Add(wait + 5*time.Second)
	}
	e.mu.Unlock()
	var b []byte
	var resolved string
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		if wait > 0 {
			select {
			case <-ctx.Done():
				return payload{}, ctx.Err()
			case <-time.After(wait):
			}
		}
		b, err = readPortal(ctx, raw, int64(responseLimit(raw)))
		if location, moved := err.(*publichttp.PortalLocation); moved {
			if !validFileLocation(ctx, raw, location.URL) {
				return payload{}, fail("unsupported_endpoint", "unapproved file destination")
			}
			resolved = location.URL
			b, err = readPortal(ctx, resolved, maxResponse)
			if _, again := err.(*publichttp.PortalLocation); again {
				return payload{}, fail("unsupported_endpoint", "multiple redirects are disabled")
			}
		}
		apiErr, ok := err.(*snapshot.Error)
		if !ok || apiErr.Code != "rate_limited" || u.Host != "opendata.reus.cat" {
			break
		}
		wait = 6 * time.Second
	}
	if err != nil {
		return payload{}, err
	}
	now = time.Now().UTC()
	p := payload{Source{ResolvedURL: resolved, URL: raw, AccessDate: now.Format(time.DateOnly), SHA256: snapshot.Hash(b), Bytes: len(b)}, b}
	if realTimeURL(raw) {
		p.FetchedAt = now.Format(time.RFC3339)
		return p, nil
	}
	e.mu.Lock()
	used := 0
	for _, x := range e.cache {
		used += len(x.p.Data)
	}
	if e.cache == nil || used+len(b) > 32<<20 || len(e.cache) >= 128 {
		e.cache = make(map[string]cacheItem)
	}
	e.cache[raw] = cacheItem{p, now}
	e.mu.Unlock()
	return p, nil
}
func (e *Engine) Run(op string) func(context.Context, string, Request) (Result, error) {
	return func(ctx context.Context, store string, q Request) (Result, error) {
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		result, _, err := execute(ctx, op, q, e.download)
		return result, err
	}
}
