package sourcedir

import (
	"fmt"
	"regexp"
)

// Revision carries one publisher field from a verified directory entry.
// Kind describes what the field dates, not the freshness of any observation.
// Keep the original precision and zone spelling for the comparison layer.
type Revision struct {
	Field      string `json:"field"`
	Value      string `json:"value"`
	Kind       string `json:"kind"`
	ResourceID string `json:"resource_id,omitempty"`
}

const maxRevisionResources = 1024

var revisionResourceID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
var revisionStamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}([T ][0-9]{2}:[0-9]{2}:[0-9]{2}([.][0-9]{1,9})?(Z|[+-][0-9]{2}:?[0-9]{2})?)?$`)

func (r *Row) readRevisions(m object) {
	// Accept only date-shaped strings from known paths. The downstream
	// time parser checks calendar validity and comparability of clocks.
	add := func(path, kind, id string, raw any) {
		v, ok := raw.(string)
		if ok && len(v) <= 35 && revisionStamp.MatchString(v) {
			r.Revisions = append(r.Revisions, Revision{Field: path, Value: v, Kind: kind, ResourceID: id})
		}
	}
	switch r.API {
	case "ckan":
		add("metadata_modified", "metadata", "", m["metadata_modified"])
		resources := items(m["resources"])
		if len(resources) > maxRevisionResources {
			return
		}
		// An ID must identify exactly one resource, even if a duplicate
		// lacks a timestamp. Never choose by position or newest date.
		counts := make(map[string]int, len(resources))
		for _, raw := range resources {
			id, _ := obj(raw)["id"].(string)
			if revisionResourceID.MatchString(id) {
				counts[id]++
			}
		}
		for i, raw := range resources {
			resource := obj(raw)
			id, _ := resource["id"].(string)
			if counts[id] == 1 {
				add(fmt.Sprintf("resources[%d].last_modified", i), "resource", id, resource["last_modified"])
			}
		}
	case "socrata":
		resource := obj(m["resource"])
		add("resource.data_updated_at", "data", "", resource["data_updated_at"])
		add("resource.metadata_updated_at", "metadata", "", resource["metadata_updated_at"])
		add("resource.updatedAt", "unknown", "", resource["updatedAt"])
	case "opendatasoft":
		// Processing alone cannot establish that published values changed.
		meta := obj(obj(m["metas"])["default"])
		r.Records = count(meta["records_count"])
		add("metas.default.metadata_processed", "metadata", "", meta["metadata_processed"])
		add("metas.default.data_processed", "unknown", "", meta["data_processed"])
		add("metas.default.modified", "unknown", "", meta["modified"])
	}
}
