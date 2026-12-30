package portals

import (
	"context"
	"encoding/json"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// DataStoreCatalog binds CKAN page replays to the verified bulk catalogue.
// The catalogue is read once per batch. Only active public resources with
// a matching package ID can be selected.
type DataStoreCatalog struct {
	resources map[string]Seed
}

func NewDataStoreCatalog(portal string, src Source, raw []byte) (*DataStoreCatalog, error) {
	if _, err := time.Parse(time.DateOnly, src.AccessDate); err != nil || src.Extract != nil || src.ResolvedURL != "" || len(raw) > 32<<20 || src.Bytes != len(raw) || src.SHA256 != snapshot.Hash(raw) {
		return nil, fail("digest_mismatch", "invalid bulk catalogue receipt")
	}
	seeds, err := ckanDiscovery(portal, src, raw, nil)
	if err != nil {
		return nil, err
	}
	c := &DataStoreCatalog{resources: map[string]Seed{}}
	for _, s := range seeds {
		var m struct {
			Result struct {
				Resources []struct {
					ID, State string
					Package   string `json:"package_id"`
					Active    bool   `json:"datastore_active"`
					Token     string `json:"token_required"`
				}
			}
		}
		if json.Unmarshal(s.Metadata, &m) != nil {
			return nil, fail("schema_changed", "invalid resource flags")
		}
		for _, r := range m.Result.Resources {
			if !r.Active || r.State != "active" || r.Package != s.DatasetID || r.Token != "" && r.Token != "No" {
				continue
			}
			if _, ok := c.resources[r.ID]; ok {
				return nil, fail("schema_changed", "ambiguous resource ID")
			}
			c.resources[r.ID] = s
		}
	}
	return c, nil
}

func (c *DataStoreCatalog) Has(datasetID, resourceID string) bool {
	s, ok := c.resources[resourceID]
	return ok && s.DatasetID == datasetID
}

// Page never fetches. Reconstruct the native five-row capture from the two
// supplied receipts. Installation is explicit. Both paths replay the exact
// expected content address from disk, including the read-only path.
func (c *DataStoreCatalog) Page(ctx context.Context, store, datasetID, resourceID string, src Source, raw []byte, install bool) (Result, error) {
	if store == "" || !c.Has(datasetID, resourceID) || len(raw) > 512<<10 || src.Extract != nil || src.ResolvedURL != "" {
		return Result{}, fail("invalid_request", "expected an eligible bounded DataStore page")
	}
	s := c.resources[resourceID]
	q := Request{Portal: s.Portal, DatasetID: datasetID, ResourceID: resourceID, Limit: 5}
	meta := s.MetadataSource
	meta.Extract = &Extract{SHA256: snapshot.Hash(s.Metadata), Bytes: len(s.Metadata)}
	pages := []payload{{meta, s.Metadata}, {src, raw}}
	i := 0
	result, inputs, err := execute(ctx, "query", q, func(_ context.Context, url string) (payload, error) {
		if i >= len(pages) || !validInputPayload(q, url, pages[i], i == 0) {
			return payload{}, fail("digest_mismatch", "unexpected DataStore receipt")
		}
		i++
		return pages[i-1], nil
	})
	if err != nil {
		return Result{}, err
	}
	if result.Mode != "ckan_datastore" || len(inputs) != 2 {
		return Result{}, fail("schema_changed", "expected a single DataStore response")
	}
	b, err := json.Marshal(capture{version, result.Request, inputs, resultHash(result)})
	if err != nil || len(b) > maxCapture {
		return Result{}, fail("budget_exceeded", "portal capture too large")
	}
	id := snapshot.Hash(b)
	if install {
		if _, err := installCapture(store, result, b); err != nil {
			return Result{}, err
		}
	}
	return Replay(ctx, store, Lookup{ID: id})
}
