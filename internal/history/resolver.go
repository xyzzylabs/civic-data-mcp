package history

import (
	"maps"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/archives"
	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
)

// Resolver shares the archive reader's vocabulary and optional verified
// registers across all records in a single search.
type Resolver struct {
	f      finder
	byCode map[string]Entity
	names  map[string][]string
}

func NewResolver(root string) (*Resolver, error) {
	r, err := loadReferences(root)
	if err != nil {
		return nil, err
	}
	roads, err := newStreetIndex(r.streets)
	if err != nil {
		return nil, err
	}
	x := &Resolver{f: finder{targets: &targets{registers: r}, roads: roads, places: newEntityIndex(r.places)}, byCode: map[string]Entity{}, names: map[string][]string{}}
	for _, k := range slices.Sorted(maps.Keys(roads.names)) {
		e := roads.names[k]
		if e.Code == "" {
			continue
		}
		if e.Basis != "former_name" {
			x.byCode[e.Code] = e
		}
		x.names[e.Code] = append(x.names[e.Code], e.Text)
	}
	for _, k := range slices.Sorted(maps.Keys(x.f.places.places)) {
		p := x.f.places.places[k]
		if p.Code == "" {
			continue
		}
		if p.basis == "official_name" {
			x.byCode[p.Code] = Entity{Kind: "municipality", Name: p.Name, Text: p.Name, Code: p.Code, Basis: p.basis, URL: entityRegisterURL, AccessDate: entityRegisterDate}
		}
	}
	return x, nil
}

func (x *Resolver) References() []Reference { return x.f.references }

func (x *Resolver) RegisterRows(visit func(Reference, Link) error) error {
	for i, rows := range []map[string]registerRow{x.f.streets, x.f.cities} {
		ref := x.f.references[i]
		for _, code := range slices.Sorted(maps.Keys(rows)) {
			r := rows[code]
			l := Link{Dataset: ref.Dataset, Row: r.row, Name: r.name, Value: r.name, Code: code, Kind: "street", Column: "nom_oficial", Basis: "barcelona_street_code"}
			if i == 1 {
				l.Kind, l.Column, l.Basis = "municipality", "municipi", "ine_code"
			}
			if err := visit(ref, l); err != nil {
				return err
			}
		}
	}
	return nil
}

// Resolve accepts one whole name or code. Shared names and abbreviations
// cannot create a resolution. The caller still verifies each actual mention.
func (x *Resolver) Resolve(s, kind string) (Entity, []string) {
	key := catalog.Normalize(s)
	var options []Entity
	if e, ok := x.byCode[key]; ok && s == key {
		options = append(options, e)
	}
	if e := x.f.roads.names[key]; e.Code != "" {
		options = append(options, e)
	}
	if p := x.f.places.places[key]; p.Code != "" {
		e := x.byCode[p.Code]
		e.Text, e.Basis = s, p.basis
		options = append(options, e)
	}
	t := entityTokenize(s)
	if len(t.keys) > 1 && len(t.keys) <= 18 && x.f.places.organization(t, 0, false) == len(t.keys) {
		options = append(options, Entity{Kind: "organization", Text: s, Name: s, Basis: "organization_pattern"})
	}
	if kind != "" {
		options = slices.DeleteFunc(options, func(e Entity) bool { return e.Kind != kind })
	}
	if len(options) != 1 {
		return Entity{}, nil
	}
	e := options[0]
	names := []string{e.Name}
	switch e.Kind {
	case "street":
		names = append(names, x.names[e.Code]...)
	case "municipality":
		if v, ok := municipalVariants[e.Code]; ok {
			names = append(names, v.Name)
		}
	case "organization":
		for _, v := range organizationVariants(e.Name) {
			names = append(names, v.Name)
		}
	}
	seen := map[string]bool{key: true}
	var out []string
	for _, s := range names {
		k := catalog.Normalize(s)
		if !seen[k] && k != "" {
			seen[k] = true
			out = append(out, s)
		}
	}
	return e, out
}

// NameEvidence identifies the reviewed relations behind query expansion.
// Neither the access day nor a name's period is a date for the result.
func (x *Resolver) NameEvidence(e Entity) []Entity {
	var out []Entity
	switch e.Kind {
	case "organization":
		return organizationVariants(e.Name)
	case "municipality":
		if v, ok := municipalVariants[e.Code]; ok {
			v.Kind, v.Role, v.Code, v.Basis, v.Text = e.Kind, "variant", e.Code, "alias", e.Name
			out = append(out, v)
		}
	case "street":
		for _, v := range x.f.roads.byCode[e.Code] {
			out = append(out, Entity{Kind: e.Kind, Role: "variant", Period: v.period(), Code: v.Code, Name: v.Former, Text: v.Current, Basis: "former_name", URL: v.URL, AccessDate: v.AccessDate})
		}
	}
	return out
}

// OrganizationVariants returns direct reviewed edges only.
func OrganizationVariants(name string) []Entity { return organizationVariants(name) }

func (x *Resolver) Description(item archives.Item) (Hit, error) {
	h, _, err := x.f.describe(item)
	return h, err
}

func (x *Resolver) Text(text string) []Entity {
	es := x.f.places.extractEntities("titles", text)
	es = append(es, x.f.roads.extract("newspaper_text", text)...)
	for i := range es {
		es[i].Field = "newspaper_text"
	}
	return es
}

// Keep catalogue title dates distinct from data coverage and access dates.
func (x *Resolver) Metadata(title, publisher string) ([]Entity, []Date) {
	es := x.f.places.extractEntities("titles", title)
	es = append(es, x.f.roads.extract("titles", title)...)
	if strings.TrimSpace(publisher) != "" {
		es = append(es, x.f.places.extractEntities("publishers", publisher)...)
	}
	return es, extractDates("titles", title)
}
