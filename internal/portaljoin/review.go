package portaljoin

import (
	"slices"
	"strings"
)

// Review records exceptions to automatic coverage planning. RejectDates are
// calendar days to exclude before rolling up periods, even for annual plans.
type Review struct {
	SuspectDates []string `json:"suspect_dates,omitempty"`
	TimeFields   []string `json:"time_fields,omitempty"`
	Manual       bool     `json:"manual,omitempty"`
	Cautions     []string `json:"cautions,omitempty"`
	RejectDates  []string `json:"reject_dates,omitempty"`
}

// ReviewFields leaves the original catalogue profile intact for replay.
// Scope each exception to the publisher, dataset and relevant field. See
// docs/coverage-review.md for the metadata and the limits of these decisions.
func ReviewFields(portal, dataset string, timeFields []string) Review {
	r := Review{TimeFields: slices.Clone(timeFields)}
	var field string
	if len(timeFields) == 1 {
		field = strings.ToLower(timeFields[0])
	}
	warn := func(s string) { r.Cautions = append(r.Cautions, s) }
	switch portal {
	case "generalitat":
		switch dataset {
		case "iqpi-zasj":
			if field == "data_naix" || field == "campanya" {
				if field == "data_naix" {
					r.TimeFields = []string{"campanya"}
				}
				warn("Use the DUN campaign year. The holder's birth year is unrelated to campaign coverage.")
			}
		case "q8hv-6y23":
			if field == "data_registre" {
				r.RejectDates = []string{"2010-04-29"}
				warn("The publisher assigns 2010-04-29 to older archives. Exclude this ambiguous registration date.")
			}
		case "8aaj-ypcb", "375x-2wzk", "j8h8-vxug", "txkt-yjtq", "v8i4-fa4q":
			warn("Coordinates represent municipalities. Distances between individual sites cannot be inferred.")
			if dataset == "8aaj-ypcb" && field == "any" {
				r.Manual = true
				warn("The year describes indicator creation. Verify the reference period before joining.")
			}
			if dataset == "j8h8-vxug" && field == "any" {
				warn("The housing series is quarterly. A year groups multiple quarters.")
			}
		case "metd-yv3q":
			if field == "data_crema" {
				warn("The burn field is declared as a date. Midnight timestamps do not establish an observed hour.")
			}
		case "yqwd-vj5e":
			if field == "data_inici" {
				warn("Station commissioning dates do not establish weather observation coverage.")
			}
		case "8anv-dihv":
			if field == "data_conformitat" {
				warn("This date records administrative approval. It cannot establish service availability.")
			}
		case "6rmj-sr5j", "qkea-bw4p":
			if field == "any" {
				warn("The EU payment accounting year can differ from the project activity period.")
			}
		case "e2ef-eiqj", "wjaf-jxmt":
			if field == "any" {
				warn("The label represents the first calendar year of the academic year.")
			}
		case "k288-dig3":
			if field == "any" {
				warn("The year labels a snapshot at year end or the latest update for the current year.")
			}
		}
	case "barcelona":
		switch dataset {
		case "263e635b-eaf4-4b66-9156-09f4331d5017":
			if field == "codi" {
				r.Manual = true
				warn("CODI is a code field with timestamp-like values. Verify a separate observation date before joining.")
			}
		case "740f191e-49bb-41a9-8f84-ea887495b74a", "773debdd-f739-46d2-b127-2d9e32b4477c",
			"802c9d1b-11d5-4f74-a319-0fcf23b96d56", "e8e20e82-eef6-4185-ab8e-7c95c22695fb",
			"d317dc43-f086-4060-a177-634c6db7d916":
			if field == "data_alta" {
				r.SuspectDates = []string{"1900-01-01", "2000-01-01"}
				warn("Inventory dates 1900-01-01 and 2000-01-01 may be placeholders. Automatic plans omit these dates as a precaution.")
			}
		case "9bb28151-ea67-4724-8d59-3c93376cd175", "9cefbfa2-bcdf-44a0-b63a-372b48f9da93":
			if field == "data_explo" {
				warn("Treat DATA_EXPLO as a snapshot label. It cannot establish the permit validity interval.")
			}
		case "82dc847a-661d-4701-a582-b0c1aba89b2a":
			if field == "data_alta" {
				warn("Station registration dates do not establish weather observation coverage.")
			}
		}
	case "aoc":
		if dataset == "1ebd735c-96e6-449a-9855-e86e9b2675f4" && field == "data_alta" {
			r.Manual = true
			warn("Mixed midnight and late evening timestamps have no offset. Confirm the source timezone before selecting a period.")
		}
		if dataset == "3c7f8ae9-0047-416f-911d-b18e460d76b9" {
			warn("Missing incident locations are assigned to Tarragona city hall. Nearby matches may be artificial.")
		}
	}
	return r
}
