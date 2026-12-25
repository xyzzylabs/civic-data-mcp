package indicators

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type AuditQuery struct {
	FreshnessStatus   string        `json:"freshness_status,omitempty" jsonschema:"Filter direct references on publisher data timestamps. Implies linked_only. Potential lag never establishes stale values."`
	Values            *ValueRequest `json:"values,omitempty" jsonschema:"Compare explicit offline sample pages for two selected catalog IDs and one shared measurement. Requires verify and exact key fields."`
	DocStatus         string        `json:"documentation_status,omitempty" jsonschema:"Filter candidate pairs by dataset-level documentation evidence before pagination."`
	LinkedOnly        bool          `json:"linked_only,omitempty" jsonschema:"Require a direct publisher reference between the two dataset IDs, including pairs with dissimilar titles."`
	UnitStatus        string        `json:"unit_status,omitempty" jsonschema:"Filter rows on a shared measurement after counting. Unit and method filters must apply to the same ID."`
	MethodStatus      string        `json:"method_status,omitempty"`
	TerritoryStatus   string        `json:"territory_status,omitempty" jsonschema:"Filter verified catalog samples by territory evidence after counting."`
	MatchMeasurements bool          `json:"match_measurements,omitempty" jsonschema:"Also discover pairs by shared measurement IDs even when titles and schemas differ."`
	Measurement       string        `json:"measurement,omitempty" jsonschema:"Require this shared measurement ID. Implies match_measurements and restricts alignment counts to that ID."`
	TerritoryTableIDs []string      `json:"territory_table_ids,omitempty" jsonschema:"Optional pinned municipal boundaries for verified catalog pages or mapped table keys."`
	SampleStatus      string        `json:"sample_status,omitempty" jsonschema:"Optional row filter after verification. Summary counts cover all candidates."`

	Scope
	PageRequest
	Left        string `json:"left_id,omitempty" jsonschema:"Restrict to an anchor source_id. Provide both IDs to inspect an arbitrary pair."`
	Right       string `json:"right_id,omitempty"`
	CrossOnly   bool   `json:"cross_publisher_only,omitempty" jsonschema:"Require distinct nonempty organization labels, including on the same portal. Does not verify legal independence."`
	CrossPortal bool   `json:"cross_portal_only,omitempty"`
	Exact       bool   `json:"exact_titles_only,omitempty"`
	Verify      bool   `json:"verify,omitempty" jsonschema:"Recheck all selected catalog candidate samples or two explicitly selected mapped sources."`
}
type Pair struct {
	Freshness     *Freshness          `json:"freshness,omitempty"`
	Values        *ValueCheck         `json:"values,omitempty"`
	Documentation *PairDocumentation  `json:"documentation,omitempty"`
	Alignment     []MeasureMatch      `json:"alignment,omitempty"`
	Territory     *TerritoryAlignment `json:"territory,omitempty"`
	Left          Reference           `json:"left"`
	Right         Reference           `json:"right"`
	Publishers    string              `json:"publisher_relation"`
	CrossPortal   bool                `json:"cross_portal"`
	Exact         bool                `json:"exact_title"`
	Schema        string              `json:"schema_relation"`
	Verdict       string              `json:"verdict"`
	Reasons       []string            `json:"reasons"`
	Measures      []string            `json:"shared_indicators,omitempty"`
	Sample        *SampleCheck        `json:"sample,omitempty"`
	Mapping       *MappingCheck       `json:"mapping,omitempty"`
}
type AuditCounts struct {
	Freshness     map[string]int  `json:"freshness,omitempty"`
	Documentation map[string]int  `json:"documentation,omitempty"`
	SourceLinks   int             `json:"source_links,omitempty"`
	Alignment     AlignmentCounts `json:"alignment"`
	Verified      map[string]int  `json:"sample_checks,omitempty"`
	Checked       int             `json:"verified_captures,omitempty"`

	Pairs    int            `json:"candidate_pairs"`
	Exact    int            `json:"exact_titles"`
	Schemas  int            `json:"same_schema"`
	Unknown  int            `json:"schema_unknown"`
	Labels   map[string]int `json:"by_publisher_relation"`
	Verdicts map[string]int `json:"by_verdict"`
}
type Audit struct {
	Version   string         `json:"version"`
	Request   AuditQuery     `json:"request"`
	Inventory Inventory      `json:"inventory"`
	Possible  int            `json:"possible_pairs"`
	Coverage  map[string]int `json:"all_publisher_relations"`
	Summary   AuditCounts    `json:"summary"`
	Rows      []Pair         `json:"rows"`
	Total     int            `json:"total"`
	Next      *int           `json:"next_offset,omitempty"`
	Note      string         `json:"note"`
	Digest    string         `json:"result_sha256,omitempty"`
}
type marker struct {
	doc          docMarker
	level        string
	measured     map[string]measureHint
	sampleHash   string
	label, title string
	terms        map[string]bool
	contracts    map[string]Definition
}

func publisherKey(s string) string {
	// Treat a trailing parenthesized acronym as an alias of the full
	// organization name only if the latter spells out those initials.
	s = strings.TrimSpace(s)
	if a, b, ok := strings.Cut(s, " ("); ok && strings.HasSuffix(b, ")") {
		var initials strings.Builder
		for _, w := range strings.Fields(catalog.Normalize(a)) {
			if slices.Contains([]string{"de", "del", "la", "els", "les", "i", "y", "of", "the"}, w) {
				continue
			}
			for _, r := range w {
				initials.WriteRune(r)
				break
			}
		}
		if initials.Len() >= 2 && initials.String() == catalog.Normalize(strings.TrimSuffix(b, ")")) {
			s = a
		}
	}
	return catalog.Normalize(s)
}
func relation(a, b string) string {
	if a == "" || b == "" {
		return "unknown"
	}
	if a == b {
		return "same_label"
	}
	return "different_labels"
}
func mark(s SemanticSource) marker {
	m := marker{doc: indexDoc(s), measured: measurementIndex(s), level: territoryHint(s), label: publisherKey(s.Publisher), title: catalog.Normalize(s.Title), contracts: map[string]Definition{}}
	m.terms = tokens(m.title)
	for _, d := range s.defs {
		m.contracts[d.Indicator] = d.Definition
	}
	return m
}
func (c *AuditCounts) add(p Pair) {
	c.Pairs++
	if p.Freshness != nil {
		increment(&c.Freshness, p.Freshness.Status)
	}
	increment(&c.Documentation, docStatus(p))
	if p.Documentation != nil && p.Documentation.Link != "" {
		c.SourceLinks++
	}
	if p.Exact {
		c.Exact++
	}
	if p.Schema == "same" {
		c.Schemas++
	}
	if p.Schema == "unknown" || p.Schema == "same_fields_types_unknown" {
		c.Unknown++
	}
	c.Labels[p.Publishers]++
	c.Verdicts[p.Verdict]++
}
func classifyPair(x, y *SemanticSource, a, b marker, common int, q AuditQuery) (Pair, bool) {
	if q.LinkedOnly && !a.doc.references(b.doc) {
		return Pair{}, false
	}
	match := (q.MatchMeasurements || q.Measurement != "" || q.UnitStatus != "" || q.MethodStatus != "") && sharedMeasurement(a, b, q.Measurement)
	if q.Measurement != "" && !match {
		return Pair{}, false
	}
	exact := x.Title != "" && x.Title == y.Title
	title := exact || a.title != "" && a.title == b.title
	near := common >= 2 && 5*common >= 3*(len(a.terms)+len(b.terms)-common)
	schema := x.ProfileColumns >= 3 && x.Schema != "" && x.Schema == y.Schema
	artifact := x.SHA != "" && x.SHA == y.SHA || x.TableID != "" && x.TableID == y.TableID || x.SnapshotID != "" && x.SnapshotID == y.SnapshotID || x.CaptureID != "" && x.CaptureID == y.CaptureID
	var shared []string
	for k := range a.contracts {
		if _, ok := b.contracts[k]; ok {
			shared = append(shared, k)
		}
	}
	sameSample := a.sampleHash != "" && a.sampleHash == b.sampleHash
	if q.Right == "" && !q.LinkedOnly && !match && !title && !near && !schema && !sameSample && !artifact && len(shared) == 0 {
		return Pair{}, false
	}
	slices.Sort(shared)
	p := Pair{Left: x.Reference, Right: y.Reference, Publishers: relation(a.label, b.label), CrossPortal: x.Portal != "" && y.Portal != "" && x.Portal != y.Portal, Exact: exact, Schema: "unknown", Verdict: "unresolved", Measures: shared}
	p.Documentation = matchDocs(a.doc, b.doc)
	p.Freshness = freshness(a.doc, b.doc, p.Documentation)
	if p.Documentation != nil && p.Documentation.Link != "" {
		p.Reasons = append(p.Reasons, "publisher_reference")
		p.Verdict = "reference_candidate"
	}
	if x.Names != "" && y.Names != "" {
		p.Schema = "different_fields"
		if x.Names == y.Names {
			p.Schema = "same_fields_types_unknown"
		}
	}
	if x.Schema != "" && y.Schema != "" {
		p.Schema = "different"
		if x.Schema == y.Schema {
			p.Schema = "same"
		}
	}
	if match {
		p.Verdict = "measurement_candidate"
		p.Reasons = append(p.Reasons, "shared_measurement_id")
	}
	switch {
	case exact:
		p.Reasons = append(p.Reasons, "exact_title")
	case title:
		p.Reasons = append(p.Reasons, "normalized_title")
	case near:
		p.Reasons = append(p.Reasons, "overlapping_title_tokens")
	}
	if title || near {
		p.Verdict = "title_candidate"
	}
	if schema {
		p.Reasons = append(p.Reasons, "same_names_and_declared_types")
		p.Verdict = "schema_candidate"
	}
	if sameSample {
		p.Reasons = append(p.Reasons, "identical_nonempty_sample")
		if p.Verdict == "unresolved" {
			p.Verdict = "sample_candidate"
		}
	}
	if artifact {
		p.Reasons = append(p.Reasons, "shared_pin_or_capture")
		p.Verdict = "shared_artifact"
	}
	if len(shared) > 0 {
		consistent := len(a.contracts) == len(b.contracts) && len(a.contracts) == len(shared)
		if !consistent {
			p.Reasons = append(p.Reasons, "indicator_set_differs")
		}
		for _, k := range shared {
			l, r := a.contracts[k], b.contracts[k]
			reasons := differences(l, r)
			if len(reasons) > 0 {
				consistent = false
			}
			for _, reason := range reasons {
				if !slices.Contains(p.Reasons, reason) {
					p.Reasons = append(p.Reasons, reason)
				}
			}
			if (l.Start != r.Start || l.End != r.End) && !slices.Contains(p.Reasons, "window_differs") {
				p.Reasons = append(p.Reasons, "window_differs")
			}
		}
		if consistent {
			p.Verdict = "equivalent_definition"
			p.Reasons = append(p.Reasons, "matching_measurement_contracts")
		} else {
			p.Verdict = "contract_differs"
		}
	} else {
		p.Reasons = append(p.Reasons, "no_shared_reviewed_indicator")
	}
	return p, true
}

type position struct {
	left, right int
	priority    int
	docStatus   string
	freshness   string
}

func weight(p Pair) int {
	switch p.Verdict {
	case "equivalent_definition":
		return 0
	case "shared_artifact":
		return 1
	case "schema_candidate":
		return 2
	case "contract_differs":
		return 3
	}
	if p.Exact {
		return 4
	}
	return 5
}

// Count token intersections once per source. Only retain bounded offsets,
// never a Cartesian product of rows or copies of all dataset descriptions.
func (e library) audit(ctx context.Context, root string, q AuditQuery) (Audit, error) {
	if q.FreshnessStatus != "" {
		q.LinkedOnly = true
	}
	if q.Right != "" && (q.Left == "" || q.Left == q.Right) {
		return Audit{}, invalid("select two different source IDs")
	}
	if q.Values != nil && (!q.Verify || q.CatalogID == "" || q.Right == "" || q.Measurement == "" || q.Offset != 0) {
		return Audit{}, invalid("values require catalog_id, verify, left_id, right_id, measurement and offset zero")
	}
	if q.Limit == 0 {
		q.Limit = 10
	}
	all, inv, err := e.collect(ctx, root, &q.Scope)
	if err != nil {
		return Audit{}, err
	}
	if (q.DocStatus != "" || q.LinkedOnly) && q.Origin != "directory" && q.Origin != "catalog" {
		return Audit{}, invalid("documentation filters require directory or catalog")
	}
	if (q.SampleStatus != "" || q.TerritoryStatus != "") && (!q.Verify || q.Origin != "catalog") {
		return Audit{}, invalid("sample_status and territory_status require verified catalog candidates")
	}
	if q.Verify && q.Origin != "catalog" && !(q.Origin == "mapping" && q.Right != "") {
		return Audit{}, invalid("verify supports catalog samples or two explicit mapping IDs")
	}
	if len(q.TerritoryTableIDs) > 0 && !q.Verify {
		return Audit{}, invalid("territory_table_ids require verify")
	}
	areas, err := loadTerritoryIndex(ctx, root, q.TerritoryTableIDs)
	if err != nil {
		return Audit{}, err
	}
	o := Audit{Version: "equivalence-audit/v1", Request: q, Inventory: inv, Possible: len(all) * (len(all) - 1) / 2, Coverage: map[string]int{}, Summary: AuditCounts{Labels: map[string]int{}, Verdicts: map[string]int{}}, Rows: []Pair{}, Note: "All publisher relations count unordered pairs before filtering. Summary counts precede status filters and pagination. Documentation hints are unreviewed. Check upstream references and never infer independence from equal values. Verdict grades definitions and metadata. Read mapping.status for verified projections. Organization labels do not establish independence. Shared titles, fields, schemas or saved samples never establish dataset equivalence. Alignment counts units, methods and levels per shared measurement ID, territories per verified sample pair. Freshness compares published clocks for direct links. Potential lag and value discrepancies cannot identify the correct edition."}
	postings := map[string][]int{}
	seen := map[string]bool{}
	marks := make([]marker, len(all))
	for i, x := range all {
		marks[i] = mark(x)
		for t := range marks[i].terms {
			postings[t] = append(postings[t], i)
		}
		seen[x.ID] = true
	}
	if q.Left != "" && !seen[q.Left] || q.Right != "" && !seen[q.Right] {
		return Audit{}, invalid("unknown source_id in selected collection")
	}
	cache := make(map[string]sample)
	budget := int64(384 << 20)
	// Fingerprint every available, nonempty page before candidate selection.
	// A renamed release can match even when no title token is shared.
	if q.Verify && q.Origin == "catalog" {
		for i, s := range all {
			if q.Right != "" && q.Right != s.ID && q.Left != s.ID {
				continue
			}
			v, err := loadSample(ctx, root, s, cache, &budget, areas)
			if err != nil {
				return Audit{}, err
			}
			if v.rows > 0 {
				marks[i].sampleHash = v.digest
			}
		}
	}
	var ranked []position
	common := make([]int, len(all))
	for i := range all {
		if err := ctx.Err(); err != nil {
			return Audit{}, err
		}
		x := &all[i]
		clear(common)
		for t := range marks[i].terms {
			for _, j := range postings[t] {
				common[j]++
			}
		}
		for j := i + 1; j < len(all); j++ {
			y := &all[j]
			rel := relation(marks[i].label, marks[j].label)
			o.Coverage[rel]++
			if q.CrossOnly && rel != "different_labels" || q.Exact && x.Title != y.Title || q.CrossPortal && (x.Portal == "" || y.Portal == "" || x.Portal == y.Portal) ||
				q.Left != "" && q.Left != x.ID && q.Left != y.ID || q.Right != "" && q.Right != x.ID && q.Right != y.ID {
				continue
			}
			p, ok := classifyPair(x, y, marks[i], marks[j], common[j], q)
			if !ok {
				continue
			}
			if len(ranked) >= 100000 {
				return Audit{}, fail("budget_exceeded", "more than 100000 candidates. Select a left_id or a smaller collection")
			}
			if err := o.Summary.Alignment.count(marks[i], marks[j], q.Measurement); err != nil {
				return Audit{}, err
			}
			o.Summary.add(p)

			var status string
			if p.Freshness != nil {
				status = p.Freshness.Status
			}
			ranked = append(ranked, position{i, j, weight(p), docStatus(p), status})
		}
	}
	slices.SortStableFunc(ranked, func(a, b position) int { return cmp.Compare(a.priority, b.priority) })
	if q.Verify && q.Origin == "catalog" {
		o.Summary.Verified = map[string]int{}
		keep := ranked[:0]
		for _, pos := range ranked {
			if err := ctx.Err(); err != nil {
				return Audit{}, err
			}
			check, err := checkSamples(ctx, root, all[pos.left], all[pos.right], cache, &budget, areas)
			if err != nil {
				return Audit{}, err
			}
			region := alignTerritories(cache[all[pos.left].ID].areas, cache[all[pos.right].ID].areas)
			increment(&o.Summary.Alignment.Territories, region.Status)
			o.Summary.Verified[check.Status]++
			if (q.SampleStatus == "" || q.SampleStatus == check.Status) && (q.TerritoryStatus == "" || q.TerritoryStatus == region.Status) {
				keep = append(keep, pos)
			}
		}
		o.Summary.Checked = len(cache)
		ranked = keep
	}
	if q.FreshnessStatus != "" {
		ranked = slices.DeleteFunc(ranked, func(p position) bool { return p.freshness != q.FreshnessStatus })
	}
	if q.DocStatus != "" {
		ranked = slices.DeleteFunc(ranked, func(p position) bool { return p.docStatus != q.DocStatus })
	}
	if q.UnitStatus != "" || q.MethodStatus != "" {
		keep := ranked[:0]
		for _, pos := range ranked {
			if err := ctx.Err(); err != nil {
				return Audit{}, err
			}
			a, b := marks[pos.left], marks[pos.right]
			commonMeasurements(a, b, q.Measurement, func(id string) bool {
				v := alignment(id, a, b)
				if (q.UnitStatus == "" || q.UnitStatus == v.Units.Status) && (q.MethodStatus == "" || q.MethodStatus == v.Method.Status) {
					keep = append(keep, pos)
					return false
				}
				return true
			})
		}
		ranked = keep
	}
	if q.Values != nil && (q.Origin != "catalog" || len(ranked) != 1) {
		return Audit{}, invalid("values require one matching catalog pair with a shared measurement")
	}
	o.Total = len(ranked)
	end := min(q.Offset+q.Limit, len(ranked))
	if end < len(ranked) {
		o.Next = &end
	}
	for _, pos := range ranked[min(q.Offset, end):end] {
		i, j := pos.left, pos.right
		if q.Left == all[j].ID {
			i, j = j, i
		}
		a, b := all[i], all[j]
		common := 0
		for k := range marks[i].terms {
			if marks[j].terms[k] {
				common++
			}
		}
		pair, _ := classifyPair(&a, &b, marks[i], marks[j], common, q)
		pair.Alignment = matchFields(marks[i], marks[j], q.Measurement)
		if q.Verify {
			if q.Origin == "catalog" {
				check, err := checkSamples(ctx, root, a, b, cache, &budget, areas)
				if err != nil {
					return Audit{}, err
				}
				pair.Sample = &check
				territory := alignTerritories(cache[a.ID].areas, cache[b.ID].areas)
				pair.Territory = &territory
				if q.Values != nil {
					pair.Values, err = compareSamples(ctx, root, a, b, q.Measurement, *q.Values, areas, pair.Freshness)
					if err != nil {
						return Audit{}, err
					}
				}
			} else {
				check, err := verifyMappings(ctx, root, a, b, areas)
				if err != nil {
					return Audit{}, err
				}
				pair.Mapping = &check
			}
		}
		if pair.Freshness != nil && pair.Values != nil {
			pair.Freshness.ValueEvidence = pair.Values.Status
		}
		o.Rows = append(o.Rows, pair)
	}
	o.Digest, err = seal(o)
	return o, err
}

type sample struct {
	areas       territorySample
	rows        int
	more        bool
	digest      string
	territories map[string]bool
}
type SampleCheck struct {
	Status           string `json:"status"`
	LeftID           string `json:"left_capture_id,omitempty"`
	RightID          string `json:"right_capture_id,omitempty"`
	LeftRows         int    `json:"left_rows"`
	RightRows        int    `json:"right_rows"`
	LeftMore         bool   `json:"left_more"`
	RightMore        bool   `json:"right_more"`
	TerritoryOverlap *int   `json:"common_entity_codes,omitempty"`
}

func rowHash(row map[string]any) string { b, _ := json.Marshal(row); return snapshot.Hash(b) }
