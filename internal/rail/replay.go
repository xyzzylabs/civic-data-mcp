package rail

import "context"

// ReplayEntries resolves the complete history selection before pagination.
// All selected observations contribute to counts even in a one-row response.
// The reliability tool ignores alerts and accepts only a single schedule ID.
func ReplayEntries(ctx context.Context, root string, q HistoryRequest, reliability bool) ([]Entry, error) {
	hits, err := readEntries(ctx, root, q)
	if err != nil || !reliability {
		return hits, err
	}
	used := hits[:0]
	for _, v := range hits {
		if v.Kind == "vehicle_positions" || v.Kind == "trip_updates" {
			used = append(used, v)
		}
	}
	return used, nil
}
