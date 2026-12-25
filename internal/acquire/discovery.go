package acquire

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type PortalRequest struct {
	Query  string `json:"query" jsonschema:"Public keywords sent to the Barcelona CKAN catalogue. Do not send sensitive information."`
	Limit  int    `json:"limit,omitempty"`
	Offset int    `json:"offset,omitempty"`
}
type PortalResult struct {
	URL        string    `json:"url"`
	AccessDate string    `json:"access_date"`
	SHA256     string    `json:"sha256"`
	Total      int       `json:"total"`
	Matches    []Package `json:"matches"`
}
type Package struct {
	DatasetID     string   `json:"dataset_id"`
	Name          string   `json:"name"`
	Title         string   `json:"title"`
	ResourceCount int      `json:"resource_count"`
	SourceKeys    []string `json:"source_keys" jsonschema:"Reviewed resources only. Other results are metadata only."`
}

func (a Engine) Portal(ctx context.Context, _ string, q PortalRequest) (PortalResult, error) {
	out := PortalResult{Matches: []Package{}}
	if q.Limit == 0 {
		q.Limit = 5
	}
	if strings.TrimSpace(q.Query) == "" || q.Limit < 1 || q.Limit > 20 || q.Offset < 0 || q.Offset > 10000 {
		return out, fail("invalid_request", "expected public keywords, offset 0..10000, limit 1..20")
	}
	params := url.Values{"q": {q.Query}, "rows": {strconv.Itoa(q.Limit)}, "start": {strconv.Itoa(q.Offset)}}
	var b bytes.Buffer
	final, err := a.fetch(ctx, "https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_search?"+params.Encode(), &b, 8<<20)
	if err != nil {
		return out, err
	}
	var obj struct {
		Success bool
		Result  struct {
			Count   int
			Results []struct {
				ID, Name, Title string
				Resources       []struct{ ID string }
			}
		}
	}
	if json.Unmarshal(b.Bytes(), &obj) != nil || !obj.Success || obj.Result.Results == nil || len(obj.Result.Results) > q.Limit {
		return out, fail("schema_changed", "invalid CKAN response")
	}
	out.URL, out.AccessDate, out.SHA256, out.Total = final, time.Now().UTC().Format(time.DateOnly), snapshot.Hash(b.Bytes()), obj.Result.Count
	for _, d := range obj.Result.Results {
		if d.ID == "" || d.Name == "" || len(d.Title) > 2048 || len(d.ID)+len(d.Name) > 512 {
			return out, fail("schema_changed", "invalid CKAN record")
		}
		item := Package{DatasetID: d.ID, Name: d.Name, Title: d.Title, ResourceCount: len(d.Resources), SourceKeys: []string{}}
		for _, s := range a.Pack.Sources {
			if s.DatasetID != d.ID {
				continue
			}
			for _, r := range d.Resources {
				if r.ID != "" && strings.Contains(s.Input.URL, "/resource/"+r.ID+"/download") {
					item.SourceKeys = append(item.SourceKeys, s.Key)
					break
				}
			}
		}
		out.Matches = append(out.Matches, item)
	}
	return out, nil
}
