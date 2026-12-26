package archives

import (
	"regexp"
	"slices"
	"strings"
)

// These are scoped views of Europeana records. Keep Europeana's canonical
// identifier so a union with the general adapter can collapse the same record.
const bibliotecaProtocol = "Europeana OAI-PMH / scoped EDM"

const (
	arcaProvider = "http://data.europeana.eu/organization/43"
	mdcProvider  = "http://data.europeana.eu/organization/3010"
)

var (
	arcaSlug = regexp.MustCompile(`^https___catalonica_bnc_cat_catalonicahub_lod_oai_arca_bnc_cat_[0-9]{1,20}_ent0$`)
	bcSlug   = regexp.MustCompile(`^https___catalonica_bnc_cat_catalonicahub_lod_oai_mdc_csuc_cat_[A-Za-z0-9]{1,60}____[0-9]{1,12}_ent0$`)
)

func bibliotecaID(a Archive, id string) bool {
	slug, ok := strings.CutPrefix(id, europeanaPrefix+a.ExampleSet+"/")
	if !ok {
		return false
	}
	switch a.ID {
	case "arca":
		return a.ExampleSet == "1087" && arcaSlug.MatchString(slug)
	case "bc":
		return a.ExampleSet == "773" && bcSlug.MatchString(slug)
	}
	return false
}

func bibliotecaAddress(a Archive, q Request, token string) (string, error) {
	switch q.Action {
	case "records":
		// MDC includes many other institutions. Its headers alone cannot
		// establish the digital publisher, so never list them as BC items.
		if a.ID != "arca" || q.Set != "" && q.Set != a.ExampleSet {
			return "", invalid("only ARCA identifiers in Europeana set 1087 can be listed")
		}
		q.Set = a.ExampleSet
	case "record":
		if !bibliotecaID(a, q.Identifier) {
			return "", invalid("use the published Europeana identifier for this archive")
		}
	default:
		return "", invalid("expected an archive record or ARCA identifiers")
	}
	return europeanaAddress(a, q, token)
}

func (d *decoded) biblioteca(a Archive, x stored) error {
	if x.Request.Action == "records" && x.Request.Set == "" {
		x.Request.Set = a.ExampleSet
	}
	if err := d.europeana(a, x); err != nil {
		return err
	}
	for _, item := range d.items {
		if !bibliotecaID(a, item.ID) || !slices.Contains(item.Sets, a.ExampleSet) {
			return bad()
		}
	}
	return nil
}

// Validate provider identity on the aggregation before projecting a record.
// A set number or a collection suffix alone is not proof of provenance.
func bibliotecaProvider(a Archive, m edmDocument) error {
	if len(m.Aggregations) != 1 {
		return bad()
	}
	providers := m.Aggregations[0].DataProviders
	want := arcaProvider
	if a.ID == "bc" {
		want = mdcProvider
		// Check the literal value before display cleaning. Only the linked
		// provider proxy can establish this credit, never an enrichment.
		credited := false
		for _, p := range m.Proxies {
			if len(p.Europeana) == 1 && p.Europeana[0] == "false" && slices.Contains(p.Publishers, "Biblioteca de Catalunya") {
				credited = true
			}
		}
		if !credited {
			return fail("out_of_scope", "the MDC record does not credit Biblioteca de Catalunya as publisher")
		}
	}
	if len(providers) != 1 || providers[0].Resource != want || strings.TrimSpace(providers[0].Text) != "" {
		return bad()
	}
	return nil
}
