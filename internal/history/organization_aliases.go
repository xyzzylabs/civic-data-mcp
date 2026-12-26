package history

import (
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
)

// Each pair is a directly attested relation. Never infer transitive matches
// through shared acronyms, generic names or administrative succession.
// A former_name edge is searchable in both directions. Its second form is
// the older name, regardless of which spelling appeared in the source.
type organizationPair struct {
	name, variant, basis, url string
}

const ubNamesURL = "https://www.ub.edu/omnia-nomina/terme/universitat-de-barcelona-2/"

var organizationPairs = []organizationPair{
	// The library chronology gives this founding name for 1907. The later
	// generic "Biblioteca Central" is not specific enough for expansion.
	{"Biblioteca de Catalunya", "Biblioteca de l'Institut d'Estudis Catalans", "former_name", "https://www.bnc.cat/Coneix-nos/Cronologia"},
	// The university's archival register documents the 1984 name change.
	{"Universitat Politècnica de Catalunya", "Universitat Politècnica de Barcelona", "former_name", "https://www.upc.edu/oda/ca/gestio-documental/Fitxa_01_FONSUPC.pdf#page=2"},
	{"Universitat de Barcelona", "Universidad de Barcelona", "alternate_name", ubNamesURL},
	{"Universitat de Barcelona", "University of Barcelona", "alternate_name", ubNamesURL},
	{"Universidad de Barcelona", "University of Barcelona", "alternate_name", ubNamesURL},
	{"Ajuntament de Barcelona", "Ayuntamiento de Barcelona", "alternate_name", "https://ajuntament.barcelona.cat/dretsidiversitat/es/detail/ajuntament-de-barcelona_92086028701"},
	{"Ajuntament de Barcelona", "Barcelona City Council", "alternate_name", "https://ajuntament.barcelona.cat/dretsidiversitat/en/detail/ajuntament-de-barcelona_92086028701"},
}

func organizationVariants(name string) []Entity {
	if strings.ContainsAny(name, "/;|@<>:") {
		return nil
	}
	key := catalog.Normalize(name)
	var out []Entity
	for _, pair := range organizationPairs {
		var other string
		basis := pair.basis
		switch key {
		case catalog.Normalize(pair.name):
			other = pair.variant
		case catalog.Normalize(pair.variant):
			other = pair.name
			if basis == "former_name" {
				basis = "current_name"
			}
		default:
			continue
		}
		out = append(out, Entity{Kind: "organization", Text: name, Name: other, Role: "variant", Basis: basis, URL: pair.url, AccessDate: "2026-12-25"})
	}
	return out
}
