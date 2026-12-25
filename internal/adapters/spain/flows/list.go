package flows

import (
	"context"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Inspect verifies the content-addressed index and backing file sizes.
// Read additionally verifies every input digest before returning any values.
func Inspect(root, id string) (snapshot.Snapshot, error) {
	idx, err := inspect(context.Background(), root, id, false)
	if err != nil {
		return snapshot.Snapshot{}, err
	}
	m := idx.Inputs
	name := "trips.csv.gz"
	if m.partial() {
		name += ".prefix"
	}
	return snapshot.Snapshot{ID: id, Source: snapshot.Manifest{
		Publisher: "MITMS", DatasetID: "mitms-district-trips", Parser: transform, Transform: transform,
		DistributionID: m.Municipality + "/" + m.Date, DeclaredMonth: m.Date[:7], Bytes: m.Trips.Bytes, AccessDate: m.AccessDate,
		Input:  snapshot.Pin{File: name, URL: m.Trips.URL, Catalogue: base, SHA256: m.Trips.SHA256, Synthetic: m.Synthetic},
		Counts: snapshot.Counts{Rows: idx.Audit.Inside},
	}}, nil
}
