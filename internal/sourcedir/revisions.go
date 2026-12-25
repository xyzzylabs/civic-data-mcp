package sourcedir

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Revision carries one publisher field from a verified directory entry.
// Kind describes what the field dates, not the freshness of any observation.
// Keep the original precision and zone spelling for the comparison layer.
type Revision struct {
	Field        string `json:"field"`
	Value        string `json:"value"`
	Kind         string `json:"kind"`
	ResourceID   string `json:"resource_id,omitempty"`
	distribution resourceDistribution
}

// Retain the resource URL's route only. CKAN's original_url can describe a
// different endpoint from the actual download. Neither URL is dereferenced.
type resourceDistribution struct {
	upstream string
	file     bool
	active   *bool
}

var downloadFile = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

func (r Row) resourceDistribution(id string, resource object) resourceDistribution {
	var d resourceDistribution
	if active, ok := resource["datastore_active"].(bool); ok {
		d.active = &active
	}
	raw, _ := resource["url"].(string)
	if reference(raw) == "" || strings.Contains(raw, "#") {
		return d
	}
	u, _ := url.Parse(raw)
	if strings.EqualFold(u.Host, generalitatHost) {
		if parts := generalitatPath.FindStringSubmatch(u.EscapedPath()); parts != nil {
			// The first capture matches /resource/<id>.<format>. A dataset
			// landing page is insufficient to identify a data endpoint.
			d.upstream = parts[1]
		}
	} else if strings.EqualFold(u.Host, r.Portal) && revisionResourceID.MatchString(r.ID) && u.RawQuery == "" && !u.ForceQuery {
		filename, ok := strings.CutPrefix(u.EscapedPath(), "/dataset/"+r.ID+"/resource/"+id+"/download/")
		d.file = ok && downloadFile.MatchString(filename)
	}
	return d
}

// CKANDistribution describes the selected resource against one explicit
// upstream reference. A common API target does not establish common filters,
// record coverage, freshness of downloaded bytes or DataStore parity.
func (v Revision) CKANDistribution(host, id string) (string, *bool) {
	if v.Kind != "resource" || v.ResourceID == "" || host != generalitatHost || id == "" {
		return "unknown", nil
	}
	d := v.distribution
	switch {
	case d.upstream == id:
		return "upstream_api", d.active
	case d.file:
		return "publisher_file", d.active
	default:
		return "unknown", d.active
	}
}

const maxRevisionResources = 1024

var revisionResourceID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
var revisionStamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}([T ][0-9]{2}:[0-9]{2}:[0-9]{2}([.][0-9]{1,9})?(Z|[+-][0-9]{2}:?[0-9]{2})?)?$`)

func (r *Row) readRevisions(m object) {
	// Accept only date-shaped strings from known paths. The downstream
	// time parser checks calendar validity and comparability of clocks.
	add := func(path, kind, id string, raw any) *Revision {
		v, ok := raw.(string)
		if ok && len(v) <= 35 && revisionStamp.MatchString(v) {
			r.Revisions = append(r.Revisions, Revision{Field: path, Value: v, Kind: kind, ResourceID: id})
			return &r.Revisions[len(r.Revisions)-1]
		}
		return nil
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
				if rev := add(fmt.Sprintf("resources[%d].last_modified", i), "resource", id, resource["last_modified"]); rev != nil {
					rev.distribution = r.resourceDistribution(id, resource)
				}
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
