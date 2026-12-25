// Package catalonia holds publisher rules used by portal queries.
// See docs/coverage-review.md and docs/historical-coverage.md.
package catalonia

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/core/fieldreview"
	"strings"
)

func ReviewFields(portal, dataset string, r *fieldreview.Review) {
	var field string
	if len(r.TimeFields) == 1 {
		field = strings.ToLower(r.TimeFields[0])
	}
	switch portal {
	case "generalitat":
		switch dataset {
		case "iqpi-zasj":
			if field == "data_naix" || field == "campanya" {
				if field == "data_naix" {
					r.TimeFields = []string{"campanya"}
				}
				r.Warn("Use the DUN campaign year. The holder's birth year is unrelated to campaign coverage.")
			}
		case "q8hv-6y23":
			if field == "data_registre" {
				r.RejectDates = []string{"2010-04-29"}
				r.Warn("The publisher assigns 2010-04-29 to older archives. Exclude this ambiguous registration date.")
			}
		case "8aaj-ypcb", "375x-2wzk", "j8h8-vxug", "txkt-yjtq", "v8i4-fa4q":
			r.Warn("Coordinates represent municipalities. Distances between individual sites cannot be inferred.")
			if dataset == "8aaj-ypcb" && field == "any" {
				r.Manual = true
				r.Warn("The year describes indicator creation. Verify the reference period before joining.")
			}
			if dataset == "j8h8-vxug" && field == "any" {
				r.Warn("The housing series is quarterly. A year groups multiple quarters.")
			}
		case "metd-yv3q":
			if field == "data_crema" {
				r.Warn("The burn field is declared as a date. Midnight timestamps do not establish an observed hour.")
			}
		case "yqwd-vj5e":
			if field == "data_inici" {
				r.Warn("Station commissioning dates do not establish weather observation coverage.")
			}
		case "8anv-dihv":
			if field == "data_conformitat" {
				r.Warn("This date records administrative approval. It cannot establish service availability.")
			}
		case "6rmj-sr5j", "qkea-bw4p":
			if field == "any" {
				r.Warn("The EU payment accounting year can differ from the project activity period.")
			}
		case "e2ef-eiqj", "wjaf-jxmt":
			if field == "any" {
				r.Warn("The label represents the first calendar year of the academic year.")
			}
		case "k288-dig3":
			if field == "any" {
				r.Warn("The year labels a snapshot at year end or the latest update for the current year.")
			}
		}
	case "aoc":
		if dataset == "1ebd735c-96e6-449a-9855-e86e9b2675f4" && field == "data_alta" {
			r.Manual = true
			r.Warn("Mixed midnight and late evening timestamps have no offset. Confirm the source timezone before selecting a period.")
		}
		if dataset == "3c7f8ae9-0047-416f-911d-b18e460d76b9" {
			r.Warn("Missing incident locations are assigned to Tarragona city hall. Nearby matches may be artificial.")
		}
	}
}

func AnnualOnly(portal, dataset string) bool {
	return portal == "aoc" && dataset == "02e60e3b-5a66-4b64-a20d-8f402991085a"
}

func DateOnly(portal, dataset string, fields []string) bool {
	return portal == "generalitat" && dataset == "metd-yv3q" && len(fields) == 1 && fields[0] == "data_crema"
}

func HistoryCaution(portal, dataset string) string {
	switch {
	case portal == "diba" && dataset == "dd3a6220-bcd3-482d-a4a6-a27489d682b5":
		return "Fiscal calendar and rolls only. Fiscal years can postdate publication."
	case portal == "generalitat" && dataset == "375x-2wzk":
		return "Multi-year changes are counted separately from individual calendar years."
	case portal == "generalitat" && dataset == "7vig-4syr":
		return "Offer start dates can refer to future courses. They do not prove attendance."
	case portal == "aoc" && dataset == "a912b129-7c87-4482-b0e5-c68ae875c64f":
		return "Two older releases encode latitude and longitude as a single coordinate pair."
	case portal == "generalitat" && dataset == "xsvx-ym46":
		return "The year denotes a traffic plan. Collection dates may differ."
	case portal == "generalitat" && dataset == "qg74-87s9":
		return "The month identifies records. Daily measurement completeness is unknown."
	case portal == "generalitat" && dataset == "tasf-thgu":
		return "A date does not establish hourly measurement completeness. Where scalar coordinates are unusable, a valid publisher GeoJSON point takes precedence."
	case portal == "generalitat" && dataset == "2bwe-vgpr":
		return "The publisher describes this series as superseded."
	case portal == "aoc" && dataset == "a19034e1-1b61-4b81-8672-f4733e104eaf":
		return "A date does not establish hourly measurement completeness. This feed may overlap Generalitat air data."
	}
	return ""
}
