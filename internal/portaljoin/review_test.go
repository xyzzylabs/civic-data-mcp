package portaljoin

import (
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters"
)

func TestReviewFieldsDecisions(t *testing.T) {
	for _, tc := range []struct {
		portal, dataset, field, want string
		manual                       bool
		rejected                     []string
	}{
		{"generalitat", "iqpi-zasj", "data_naix", "campanya", false, nil},
		{"generalitat", "iqpi-zasj", "campanya", "campanya", false, nil},
		{"generalitat", "q8hv-6y23", "data_registre", "data_registre", false, []string{"2010-04-29"}},
		{"generalitat", "8aaj-ypcb", "any", "any", true, nil},
		{"barcelona", "263e635b-eaf4-4b66-9156-09f4331d5017", "CODI", "CODI", true, nil},
		{"barcelona", "802c9d1b-11d5-4f74-a319-0fcf23b96d56", "Data_Alta", "Data_Alta", false, nil},
		{"barcelona", "740f191e-49bb-41a9-8f84-ea887495b74a", "Data_Alta", "Data_Alta", false, nil},
		{"barcelona", "9cefbfa2-bcdf-44a0-b63a-372b48f9da93", "DATA_EXPLO", "DATA_EXPLO", false, nil},
		{"aoc", "3c7f8ae9-0047-416f-911d-b18e460d76b9", "data_fi", "data_fi", false, nil},
		{"generalitat", "metd-yv3q", "data_crema", "data_crema", false, nil},
		{"generalitat", "j8h8-vxug", "any", "any", false, nil},
	} {
		t.Run(tc.dataset+"/"+tc.field, func(t *testing.T) {
			fields := []string{tc.field}
			got := ReviewFields(tc.portal, tc.dataset, fields)
			if !slices.Equal(got.TimeFields, []string{tc.want}) || got.Manual != tc.manual ||
				!slices.Equal(got.RejectDates, tc.rejected) || len(got.Cautions) == 0 {
				t.Fatalf("unexpected review %+v", got)
			}
			got.TimeFields[0] = "changed"
			if fields[0] != tc.field {
				t.Fatalf("review mutated profile fields %v", fields)
			}
		})
	}
}

func TestReviewFieldsScope(t *testing.T) {
	for _, tc := range []struct {
		portal, dataset string
		fields          []string
	}{
		{"aoc", "iqpi-zasj", []string{"data_naix"}},
		{"generalitat", "other", []string{"campanya"}},
		{"generalitat", "q8hv-6y23", []string{"data_alta"}},
		{"generalitat", "iqpi-zasj", nil},
		{"barcelona", "263e635b-eaf4-4b66-9156-09f4331d5017", []string{"Any", "Mes"}},
		{"barcelona", "740f191e-49bb-41a9-8f84-ea887495b74a", []string{"Data_Baixa"}},
	} {
		got := ReviewFields(tc.portal, tc.dataset, tc.fields)
		if got.Manual || len(got.Cautions)+len(got.RejectDates) != 0 || !slices.Equal(got.TimeFields, tc.fields) {
			t.Errorf("%s/%s %v received unrelated review %+v", tc.portal, tc.dataset, tc.fields, got)
		}
	}
}

func TestPrecisionBoundToPublisher(t *testing.T) {
	for _, tc := range []struct{ portal, dataset string }{
		{"barcelona", "9bb28151-ea67-4724-8d59-3c93376cd175"},
		{"barcelona", "9cefbfa2-bcdf-44a0-b63a-372b48f9da93"},
		{"barcelona", "181c302f-b866-4566-a3c9-6edfe7f23cf7"},
		{"aoc", "02e60e3b-5a66-4b64-a20d-8f402991085a"},
	} {
		q := QualityInput{Scope: Scope{Portal: tc.portal, DatasetID: tc.dataset}}
		if !q.BlockSubannual("month") || q.BlockSubannual("year") {
			t.Fatal(tc)
		}
		q.Scope.Portal = "other"
		if q.BlockSubannual("day") || adapters.AnnualOnly("other", tc.dataset) {
			t.Fatal("unrelated dataset", tc)
		}
	}
	if adapters.HistoryCaution("generalitat", "375x-2wzk") == "" || adapters.HistoryCaution("other", "375x-2wzk") != "" {
		t.Fatal("incorrect history scope")
	}
}
