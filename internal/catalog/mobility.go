package catalog

import (
	"cmp"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	RoadStateID   = roadStateID
	TravelTimeID  = travelTimeID
	GaugeValuesID = gaugeValuesID
	FlowsID       = "mitms-district-trips"
)

type Installed struct {
	Snapshot snapshot.Snapshot
	City     string
	Year     string
	Access   Access
}

func extend(groups []Match, q Request, query, p string, extra []Installed) []Match {
	datasets := configured()
	for _, item := range extra {
		s := item.Snapshot
		m := s.Source
		if m.Input.Synthetic || q.City != "" && q.City != item.City || q.Year != "" && q.Year != item.Year {
			continue
		}
		if q.Month != "" && q.Month != m.DeclaredMonth && !(item.Access.Namespace == "gauges" && strings.HasPrefix(q.Month, item.Year+"-")) {
			continue
		}
		idx := slices.IndexFunc(datasets, func(d Dataset) bool { return d.ID == m.DatasetID })
		var d Dataset
		if idx >= 0 {
			d = datasets[idx]
		} else {
			d = localMetadata(m)
		}
		if !d.accepts(p) {
			continue
		}
		reason, alias := d.match(query, q.Language)
		if reason == "" {
			continue
		}
		i := slices.IndexFunc(groups, func(g Match) bool { return g.DatasetID == d.ID && g.City == item.City && g.Publisher == m.Publisher })
		if i < 0 {
			i = len(groups)
			groups = append(groups, Match{DatasetID: d.ID, City: item.City, OriginalName: d.Name, OriginalTitle: d.Title, Publisher: m.Publisher, MetadataURL: m.Input.Catalogue, MetadataAccessDate: m.AccessDate, MatchReason: reason, MatchedAlias: alias})
		}
		g := &groups[i]
		a := item.Access
		g.Editions = append(g.Editions, Edition{Access: &a, EditionYear: item.Year, Parser: m.Parser, Transform: m.Transform, SnapshotID: s.ID, Month: m.DeclaredMonth, DistributionID: m.DistributionID, File: m.Input.File, URL: m.Input.URL, Catalogue: m.Input.Catalogue, AccessDate: m.AccessDate, SHA256: m.Input.SHA256, ObservedFirstUTC: m.ObservedFirstUTC, ObservedLastUTC: m.ObservedLastUTC})
		g.EditionCount++
	}
	for _, g := range groups {
		slices.SortStableFunc(g.Editions, func(a, b Edition) int {
			return cmp.Or(cmp.Compare(b.EditionYear, a.EditionYear), cmp.Compare(b.Month, a.Month), cmp.Compare(a.SnapshotID, b.SnapshotID))
		})
	}
	return groups
}
