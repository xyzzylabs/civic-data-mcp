package portalcatalog

// Five modes make at most 31 nonempty combinations. Count earlier partners
// by mode mask instead of enumerating all dataset pairs. As in Compatible,
// exclude repeated publisher/dataset identities and duplicate captures.
// Inclusion-exclusion adds back a pair excluded for both reasons.
func countPairs(entries []Entry, stats *Stats) {
	type identity struct{ portal, dataset, capture string }
	type histogram map[uint8]int
	bits := map[string]uint8{"space_time": 1, "municipality_time": 2, "space": 4, "municipality": 8, "time": 16}
	for mode := range stats.Modes {
		stats.Pairs[mode] = 0
	}
	frequency := map[identity]int{}
	identities := func(e *Entry, visit func(identity, int)) {
		if e.DatasetID != "" {
			visit(identity{e.Portal, e.DatasetID, ""}, -1)
		}
		if e.CaptureID != "" {
			visit(identity{"", "", e.CaptureID}, -1)
			if e.DatasetID != "" {
				visit(identity{e.Portal, e.DatasetID, e.CaptureID}, 1)
			}
		}
	}
	for i := range entries {
		if len(entries[i].Modes) > 0 {
			identities(&entries[i], func(id identity, _ int) { frequency[id]++ })
		}
	}
	all := histogram{}
	repeated := map[identity]histogram{}
	for i := range entries {
		e := &entries[i]
		var mask uint8
		for _, m := range e.Modes {
			mask |= bits[m]
		}
		if mask == 0 {
			continue
		}
		count := func(h histogram, sign int) {
			for other, n := range h {
				common := other & mask
				if common == 0 {
					continue
				}
				stats.CompatiblePairs += sign * n
				for _, m := range e.Modes {
					if common&bits[m] != 0 {
						stats.Pairs[m] += sign * n
					}
				}
			}
			h[mask]++
		}
		count(all, 1)
		identities(e, func(id identity, sign int) {
			if frequency[id] < 2 {
				return
			}
			if repeated[id] == nil {
				repeated[id] = histogram{}
			}
			count(repeated[id], sign)
		})
	}
}
