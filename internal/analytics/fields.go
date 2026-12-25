package analytics

import "time"

// PeriodGrid binds a fixed window to the same calendar and precision rules
// as analyze_series. Keys preserve both instants of a repeated local hour.
type PeriodGrid struct {
	clock     clock
	grain     string
	positions map[time.Time]int
	labels    []string
}

func NewPeriodGrid(grain, timezone, start, end string) (*PeriodGrid, error) {
	switch grain {
	case "hour", "day", "month", "year":
	default:
		return nil, invalid("unsupported grain")
	}
	c, err := newClock(timezone)
	if err != nil {
		return nil, err
	}
	bounds, err := c.window(Window{start, end})
	if err != nil {
		return nil, err
	}
	if !floor(bounds.lo, grain).Equal(bounds.lo) || !floor(bounds.hi, grain).Equal(bounds.hi) {
		return nil, invalid("align both boundaries to the requested grain")
	}
	g := &PeriodGrid{clock: c, grain: grain, positions: make(map[time.Time]int)}
	for t := bounds.lo; t.Before(bounds.hi); t = next(t, grain) {
		if len(g.labels) >= maxPeriods {
			return nil, budget("more than 20000 periods including gaps")
		}
		g.positions[t] = len(g.labels)
		g.labels = append(g.labels, period(t, grain))
	}
	return g, nil
}
func (g *PeriodGrid) Len() int           { return len(g.labels) }
func (g *PeriodGrid) Label(i int) string { return g.labels[i] }

// Index returns (-1,true) for times outside the window. An invalid,
// ambiguous or overly coarse timestamp returns (-1,false).
func (g *PeriodGrid) Index(text string) (int, bool) {
	stamp, ok := g.clock.parse(text)
	if !ok {
		return -1, false
	}
	t := floor(stamp.start, g.grain)
	if stamp.end.After(next(t, g.grain)) {
		return -1, false
	}
	if i, found := g.positions[t]; found {
		return i, true
	}
	return -1, true
}

// Decimal shares the numeric grammar and exact missing token policy of the
// analytics readers. Both flags are false when the input is invalid.
func (s Source) Decimal(text string) (value float64, ok, absent bool) {
	x, k := s.number(text)
	return x, k == valid, k == missing
}
