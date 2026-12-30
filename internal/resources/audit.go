package resources

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/payloadcheck"
)

type AuditQuery struct {
	CatalogID   string `json:"catalog_id,omitempty" jsonschema:"Optionally replay matching saved portal pages for the returned datasets. Requires the same store."`
	IndexID     string `json:"index_id,omitempty" jsonschema:"Omit with no filters to list installed resource indexes."`
	Query       string `json:"query,omitempty" jsonschema:"Literal substring in dataset title or ID. Omit for all entries."`
	DatasetID   string `json:"dataset_id,omitempty" jsonschema:"Exact dataset ID switches from dataset comparisons to individual files across all catalogs."`
	ChangesOnly bool   `json:"changes_only,omitempty"`
	Offset      int    `json:"offset,omitempty"`
	Limit       int    `json:"limit,omitempty"`
}
type Audit struct {
	Indexes []string     `json:"indexes,omitempty"`
	Version string       `json:"version"`
	Request AuditQuery   `json:"request"`
	Totals  Totals       `json:"totals"`
	Rows    []Comparison `json:"rows"`
	Total   int          `json:"total"`
	Next    *int         `json:"next_offset,omitempty"`
	Note    string       `json:"note"`
	Digest  string       `json:"result_sha256,omitempty"`
}
type Totals struct {
	PublisherDatasets int            `json:"publisher_datasets"`
	Listings          int            `json:"listings"`
	Matched           int            `json:"matched"`
	Different         int            `json:"different_url_sets"`
	Shared            int            `json:"shared_urls"`
	OnlyListing       int            `json:"listing_only_urls"`
	OnlyPublisher     int            `json:"publisher_only_urls"`
	Files             map[string]int `json:"publisher_resource_status"`
}
type Comparison struct {
	Sample        *Sample `json:"sample,omitempty"`
	DocumentSHA   string  `json:"document_sha256,omitempty"`
	Catalog       string  `json:"catalog"`
	Role          string  `json:"role"`
	Date          string  `json:"catalog_date"`
	DatasetID     string  `json:"dataset_id"`
	Title         string  `json:"title"`
	Publisher     string  `json:"publisher,omitempty"`
	Status        string  `json:"status"`
	Listed        int     `json:"resources"`
	Shared        int     `json:"shared_urls"`
	OnlyListing   int     `json:"listing_only_urls"`
	OnlyPublisher int     `json:"publisher_only_urls"`
	File          *File   `json:"file,omitempty"`
}
type File struct {
	Profile        *Profile             `json:"annual_profile,omitempty"`
	ID             string               `json:"id"`
	Name           string               `json:"name,omitempty"`
	Kind           string               `json:"kind"`
	RequestKey     string               `json:"request_sha256"`
	State          string               `json:"state"`
	CandidateBasis string               `json:"candidate_basis,omitempty"`
	CandidateIDs   []string             `json:"publisher_candidates,omitempty"`
	Check          *payloadcheck.Report `json:"check,omitempty"`
	Capture        *Capture             `json:"capture,omitempty"`
	Annual         *Annual              `json:"annual,omitempty"`
	CanAcquire     bool                 `json:"approved_for_acquisition"`
}

func (v *inventory) file(r *Resource) File {
	f := File{ID: r.ID, Name: r.Name, Kind: r.Kind, RequestKey: requestKey(r.URL), State: "metadata", Capture: r.Capture, Annual: r.Annual, CanAcquire: r.Approved != ""}
	if report, ok := v.reports[r]; ok {
		f.Check = &report
		switch {
		case report.Level == "rejected":
			f.State = "rejected"
		case !report.Valid:
			f.State = "prefix"
		case r.Capture.Scope == "sample":
			f.State = "sample_checked"
		case report.Level == "structure":
			f.State = "structure_checked"
		default:
			f.State = "file_checked"
		}
	}
	return f
}

func page(offset, limit, n int) (int, *int, error) {
	if limit == 0 {
		limit = 10
	}
	if limit < 1 || limit > 20 || offset < 0 || offset > n {
		return 0, nil, invalid("invalid page")
	}
	end := min(n, offset+limit)
	if end < n {
		return end, &end, nil
	}
	return end, nil, nil
}
func seal(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return snapshot.Hash(raw)
}

func audit(ctx context.Context, root string, q AuditQuery) (Audit, error) {
	if q.IndexID == "" {
		return indexes(root, q)
	}
	if q.DatasetID != "" && (!token.MatchString(q.DatasetID) || q.Query != "") {
		return Audit{}, invalid("use an exact dataset_id or a text query")
	}
	v, err := load(ctx, root, q.IndexID)
	if err != nil {
		return Audit{}, err
	}
	out := Audit{Version: "resource-audit/v1", Request: q, Rows: []Comparison{}, Note: "Totals precede filters. Publisher identity uses both exact ID and identifier. Different links may refer to another edition. Same-name candidates need review. File checks do not prove coverage, rights or currency."}
	t := &out.Totals
	t.PublisherDatasets = len(v.publisher)
	t.Files = map[string]int{}
	query := strings.ToLower(q.Query)
	for i := range v.index.Catalogs {
		c := &v.index.Catalogs[i]
		for j := range c.Datasets {
			if err := ctx.Err(); err != nil {
				return Audit{}, err
			}
			d := &c.Datasets[j]
			p := v.publisher[d.ID]
			row := Comparison{DocumentSHA: c.DocumentSHA, Catalog: c.ID, Role: c.Role, Date: c.AccessDate, DatasetID: d.ID, Title: d.Title, Status: "publisher", Listed: len(d.Resources)}
			urls := map[string]*Resource{}
			byName := map[[2]string][]string{}
			if c.Role == "publisher" {
				for k := range d.Resources {
					t.Files[v.file(&d.Resources[k]).State]++
				}
			} else {
				t.Listings++
				switch {
				case p.data == nil:
					row.Status = "not_in_publisher_index"
				case p.data.Identifier != d.Identifier:
					row.Status = "identifier_mismatch"
				default:
					t.Matched++
					row.Publisher = p.catalog.ID
					for k := range p.data.Resources {
						r := &p.data.Resources[k]
						urls[r.URL] = r
						key := [2]string{r.Name, r.Kind}
						if r.Name != "" {
							byName[key] = append(byName[key], r.ID)
						}
					}
					for _, r := range d.Resources {
						if urls[r.URL] != nil {
							row.Shared++
						}
					}
					row.OnlyListing = len(d.Resources) - row.Shared
					row.OnlyPublisher = len(urls) - row.Shared
					t.Shared += row.Shared
					t.OnlyListing += row.OnlyListing
					t.OnlyPublisher += row.OnlyPublisher
					row.Status = "same_urls"
					if row.OnlyPublisher+row.OnlyListing > 0 {
						row.Status = "different_urls"
						t.Different++
					}
				}
			}
			if q.ChangesOnly && (row.Status == "publisher" || row.Status == "same_urls") {
				continue
			}
			if q.DatasetID == "" {
				if query == "" || strings.Contains(strings.ToLower(d.Title), query) || strings.Contains(strings.ToLower(d.ID), query) {
					out.Rows = append(out.Rows, row)
				}
			} else if q.DatasetID == d.ID {
				var spatial map[string][]string
				if row.Publisher != "" {
					spatial = spatialCandidates(d, p.data)
				}
				for k := range d.Resources {
					r := &d.Resources[k]
					f := v.file(r)
					if r.Annual != nil && f.State == "file_checked" {
						f.Profile = v.profile(r)
					}
					if row.Publisher != "" {
						if pr := urls[r.URL]; pr != nil {
							f.State = "shared_url"
							f.CandidateIDs = []string{pr.ID}
						} else {
							f.State = "listing_only"
							ids := byName[[2]string{r.Name, r.Kind}]
							if len(ids) == 0 {
								stem, _ := shapePart(*r)
								ids = spatial[stem]
								if len(ids) > 0 {
									f.CandidateBasis = "shapefile_to_geojson"
								}
							}
							if len(ids) <= 16 {
								slices.Sort(ids)
								f.CandidateIDs = ids
							} else {
								f.State = "ambiguous_alternatives"
							}
						}
					}
					row.File = &f
					out.Rows = append(out.Rows, row)
				}
			}
		}
	}
	slices.SortFunc(out.Rows, func(a, b Comparison) int {
		if n := cmp.Compare(a.DatasetID, b.DatasetID); n != 0 {
			return n
		}
		if n := cmp.Compare(a.Catalog, b.Catalog); n != 0 {
			return n
		}
		if a.File == nil {
			return 0
		}
		return cmp.Compare(a.File.ID, b.File.ID)
	})
	out.Total = len(out.Rows)
	end, next, err := page(q.Offset, q.Limit, out.Total)
	if err != nil {
		return Audit{}, err
	}
	out.Next = next
	out.Rows = out.Rows[q.Offset:end]
	if q.CatalogID != "" {
		ids := []string{}
		for _, row := range out.Rows {
			if row.Publisher != "" || row.Role == "publisher" {
				ids = append(ids, row.DatasetID)
			}
		}
		samples, err := v.samples(ctx, root, q.CatalogID, ids)
		if err != nil {
			return Audit{}, err
		}
		for i, row := range out.Rows {
			s, ok := samples[row.DatasetID]
			if !ok || (row.Role != "publisher" && row.Publisher == "") || row.File != nil && row.File.ID != s.ResourceID {
				continue
			}
			for _, cat := range v.index.Catalogs {
				if cat.ID == row.Catalog {
					for j, d := range cat.Datasets {
						if d.ID == row.DatasetID {
							s.ListingListsResource = hasResource(&cat.Datasets[j], s.ResourceID)
							break
						}
					}
					break
				}
			}
			out.Rows[i].Sample = &s
		}
		out.Note += " Sample checks apply to saved pages on their own access dates, never to the current file."
	}
	out.Digest = seal(out)
	return out, nil
}
