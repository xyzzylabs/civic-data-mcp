// Package barcelona holds publisher rules used by portal queries.
// See docs/coverage-review.md and docs/historical-coverage.md.
package barcelona

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/core/fieldreview"
	"strings"
)

func ReviewFields(dataset string, r *fieldreview.Review) {
	var field string
	if len(r.TimeFields) == 1 {
		field = strings.ToLower(r.TimeFields[0])
	}
	switch dataset {
	case "263e635b-eaf4-4b66-9156-09f4331d5017":
		if field == "codi" {
			r.Manual = true
			r.Warn("CODI is a code field with timestamp-like values. Verify a separate observation date before joining.")
		}
	case "740f191e-49bb-41a9-8f84-ea887495b74a", "773debdd-f739-46d2-b127-2d9e32b4477c",
		"802c9d1b-11d5-4f74-a319-0fcf23b96d56", "e8e20e82-eef6-4185-ab8e-7c95c22695fb",
		"d317dc43-f086-4060-a177-634c6db7d916":
		if field == "data_alta" {
			r.SuspectDates = []string{"1900-01-01", "2000-01-01"}
			r.Warn("Inventory dates 1900-01-01 and 2000-01-01 may be placeholders. Automatic plans omit these dates as a precaution.")
		}
	case "9bb28151-ea67-4724-8d59-3c93376cd175", "9cefbfa2-bcdf-44a0-b63a-372b48f9da93":
		if field == "data_explo" {
			r.Warn("Treat DATA_EXPLO as a snapshot label. It cannot establish the permit validity interval.")
		}
	case "82dc847a-661d-4701-a582-b0c1aba89b2a":
		if field == "data_alta" {
			r.Warn("Station registration dates do not establish weather observation coverage.")
		}
	}

}

func AnnualOnly(dataset string) bool {
	switch dataset {
	case "9bb28151-ea67-4724-8d59-3c93376cd175", "9cefbfa2-bcdf-44a0-b63a-372b48f9da93", "181c302f-b866-4566-a3c9-6edfe7f23cf7":
		return true
	}
	return false
}

func HistoryCaution(dataset string) string {
	if dataset == "fe177673-0f83-42e7-b35a-ddea901be8bc" {
		return "Survey review dates can differ from release years. The 2014 resource has incompatible fields and is excluded."
	}
	return ""
}
