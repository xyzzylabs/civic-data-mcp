package portaljoin

import (
	"context"
	"slices"
	"time"
)

// Stream only the explicitly selected fields. An indexed right input can
// contain points or areas, while the streamed left side contains points,
// calendar fields and/or municipality codes. No inferred sample determines
// the precision or CRS for the rest of the file.
func streamIndexed(ctx context.Context, root string, q Request, w window, emit func(Match) error) (Result, error) {
	budget := byteLimit
	right, err := loadSide(ctx, root, q.Right, &budget)
	if err != nil {
		return Result{}, err
	}
	rs, keys, err := prepare(ctx, right, q.Right, q, w)
	if err != nil {
		return Result{}, err
	}
	left := Side{Excluded: map[string]int{}}
	scan, width, err := selectedStream(ctx, root, q, w, &left)
	if err != nil {
		return Result{}, err
	}
	return executeIndexed(ctx, 0, right, q, left, rs, width, keys, emit, scan)
}

// The stream always reads the input in q.Left. The disk path swaps inputs
// to reuse all field rules, clock conventions and exclusion accounting.
func selectedStream(ctx context.Context, root string, q Request, w window, side *Side) (scanLeft, int, error) {
	source := w.loc
	if q.Left.SourceTimezone != "" {
		loc, err := zone(q.Left.SourceTimezone)
		if err != nil {
			return nil, 0, err
		}
		source = loc
	}
	dateLabels, err := streamConventions(ctx, root, q, w, source, side)
	if err != nil {
		return nil, 0, err
	}
	width := 0
	if q.assignMunicipality() {
		width = 6
	} else if side.Municipality != nil {
		switch side.Municipality.Kind {
		case "ine5":
			width = 5
		case "ine6":
			width = 6
		}
	}
	return func(side *Side, probe func(*keyed, Row) error) error {
		input := streamInput{side: side, row: Row{}, source: source, dateLabels: dateLabels}
		offset := 0
		scope, err := scanCSV(ctx, root, q.Left, func(names, values []string) error {
			if offset == 0 {
				if err := input.bind(names, q.Left); err != nil {
					return err
				}
			}
			for _, i := range input.cols {
				input.row[names[i]] = streamCell(values[i])
			}
			k, reason, err := input.key(ctx, q, w)
			if err != nil {
				return err
			}
			k.index = offset
			offset++
			if reason != "" {
				side.Excluded[reason]++
				return nil
			}
			side.EligibleRows++
			return probe(&k, input.row)
		})
		if err != nil {
			return err
		}
		side.Scope = scope
		for _, c := range []*Candidate{side.Space, side.Municipality, side.Time} {
			if c != nil && c.Valid == 0 {
				return fail("unusable_join_key", "selected streaming field has no usable values")
			}
		}
		if input.midnightOnly && side.Time != nil && side.Time.Kind == "hour" {
			if q.Grain == "hour" {
				return fail("insufficient_precision", "midnight-only floating dates cannot establish hourly precision")
			}
			side.Time.Kind = "day"
		}
		return nil
	}, width, nil
}

// Two conventions depend on all source rows. An unqualified INE field
// can use six digits, and a floating midnight date is a calendar label
// even when converting instants would move it across a day boundary.
// Scan ahead only for those cases. The join verifies each input again.
func streamConventions(ctx context.Context, root string, q Request, w window, source *time.Location, side *Side) (bool, error) {
	in := q.Left
	town := in.MunicipalityField
	inspectTown := false
	if town != "" {
		candidates := municipalityCandidates(table{fields: []Field{{Name: town}}})
		if len(candidates) != 1 {
			return false, invalid("unsupported municipality_field on streamed input")
		}
		side.Municipality = &candidates[0]
		inspectTown = side.Municipality.Kind == "ine5"
	}
	dates := false
	if len(in.TimeFields) == 1 && q.Grain != "hour" && source.String() != w.loc.String() {
		role := timeRole(Field{Name: in.TimeFields[0]})
		dates = role == "date" || role == "period"
	}
	if !inspectTown && !dates {
		return false, nil
	}
	timePos, townPos := -1, -1
	_, err := scanCSV(ctx, root, in, func(names, values []string) error {
		if inspectTown {
			if townPos < 0 {
				townPos = slices.Index(names, town)
				if townPos < 0 {
					return invalid("unknown municipality column")
				}
			}
			code := timeText(values[townPos])
			if _, ok := timeDigits(code, 6, 6); ok {
				axis := municipalityCandidates(table{fields: []Field{{Name: town}}, rows: []Row{{town: code}}})
				side.Municipality = &axis[0]
				inspectTown = false
			}
		}
		if dates {
			if timePos < 0 {
				timePos = slices.Index(names, in.TimeFields[0])
				if timePos < 0 {
					return invalid("unknown time column")
				}
			}
			raw := timeText(values[timePos])
			if len(raw) <= 64 {
				v, ok := streamTimeValue([]string{raw}, false)
				if ok && v.grain == "hour" && (v.offset || !v.t.Equal(v.t.Truncate(24*time.Hour))) {
					dates = false
				}
			}
		}
		return nil
	})
	return dates, err
}

type streamInput struct {
	side                                *Side
	cols                                []int
	row                                 Row
	source                              *time.Location
	yearFirst, midnightOnly, dateLabels bool
	lastLabel                           string
	lastStamp                           Stamp
	lastReason                          string
}

// Validate each list separately. One column may be both a key and a
// projected value. Never silently omit a field hidden by an import pin.
func (s *streamInput) bind(names []string, in Input) error {
	if len(in.Columns) > 8 || len(in.SpaceFields) > 2 || len(in.TimeFields) > 4 {
		return invalid("too many stream columns, point fields or time fields")
	}
	lists := [][]string{in.Columns, in.MatchFields, in.SpaceFields, in.TimeFields}
	if in.MunicipalityField != "" {
		lists = append(lists, []string{in.MunicipalityField})
	}
	for _, list := range lists {
		pos, err := csvPositions(names, list)
		if err != nil {
			return err
		}
		for _, i := range pos {
			if !slices.Contains(s.cols, i) {
				s.cols = append(s.cols, i)
			}
		}
	}
	fields := make([]Field, len(s.cols))
	for i, j := range s.cols {
		fields[i] = Field{Name: names[j], Type: "text"}
	}
	if len(in.SpaceFields) > 0 {
		for _, c := range spaceCandidates(nil, fields) {
			if !slices.Equal(c.Fields, in.SpaceFields) {
				continue
			}
			if c.CRS == "" {
				if in.CRS != spaceGeographic && in.CRS != spaceUTM {
					return invalid("confirm the CRS of streamed X and Y coordinates")
				}
				c.CRS = in.CRS
				c.Note = "The caller supplied the source CRS."
			} else if in.CRS != "" && c.CRS != in.CRS {
				return invalid("conflicting CRS on the streamed point")
			}
			s.side.Space = &c
			break
		}
		if s.side.Space == nil {
			return invalid("use streamed point fields in latitude/longitude or easting/northing order")
		}
	}
	if len(in.TimeFields) > 0 {
		roles := make([]string, len(in.TimeFields))
		for i, name := range in.TimeFields {
			roles[i] = timeRole(Field{Name: name})
		}
		s.yearFirst = roles[0] == "year"
		switch {
		case s.yearFirst:
			if !slices.Equal(roles, []string{"year", "month", "day", "clock"}[:len(roles)]) {
				return invalid("expected year, month, day, clock components in order")
			}
		case roles[0] == "date" || roles[0] == "datetime" || roles[0] == "period":
			if len(roles) > 2 || len(roles) == 2 && roles[1] != "clock" {
				return invalid("use a streamed date and optional clock")
			}
		default:
			return invalid("select a year, date, period or timestamp for the streamed time axis")
		}
		s.midnightOnly = len(roles) == 1 && (roles[0] == "date" || roles[0] == "period")
		s.side.Time = &Candidate{Fields: in.TimeFields, ExplicitOnly: true, Note: "Explicit calendar fields. Slash dates use day/month/year. Floating timestamps require source_timezone. Skipped and repeated wall-clock hours are excluded."}
	}
	return nil
}

func streamCount(c *Candidate, why string) {
	switch why {
	case "":
		c.Valid++
	case "missing":
		c.Missing++
	case "unresolved":
		c.Unresolved++
	default:
		c.Invalid++
	}
}

func (s *streamInput) key(ctx context.Context, q Request, w window) (keyed, string, error) {
	var k keyed
	reason := ""
	// Count every selected axis independently even if another axis excludes
	// a row. A late coarse date invalidates the entire hourly request.
	if c := s.side.Space; c != nil {
		p, why := parseSpace(s.row, *c)
		streamCount(c, why)
		if why != "" {
			reason = why + "_space"
		}
		k.point = p
	}
	if c := s.side.Municipality; c != nil {
		code, why := parseMunicipality(s.row, *c)
		streamCount(c, why)
		if reason == "" && why != "" {
			reason = why + "_municipality"
		}
		k.code = code
	}
	if c := s.side.Time; c != nil {
		stamp, why, err := s.time(q)
		if err != nil {
			return k, "", err
		}
		streamCount(c, why)
		if reason == "" {
			if why != "" {
				reason = why + "_time"
			} else {
				reason = k.setBucket(stamp, q, w, s.source)
			}
		}
	}
	if reason == "" {
		reason = k.setKeys(s.row, q.Left.MatchFields)
	}
	if reason != "" {
		return k, reason, nil
	}
	why, err := k.applyTerritory(ctx, q, w)
	return k, why, err
}

func (s *streamInput) time(q Request) (Stamp, string, error) {
	c := s.side.Time
	var labels [4]string
	for i, name := range c.Fields {
		label := timeText(s.row[name])
		if label == "" {
			return Stamp{}, "missing", nil
		}
		if len(label) > 64 {
			return Stamp{}, "invalid", nil
		}
		labels[i] = label
	}
	if len(c.Fields) == 1 && labels[0] == s.lastLabel {
		return s.lastStamp, s.lastReason, nil
	}
	stamp, why, err := s.resolveTime(labels[:len(c.Fields)], q)
	if err == nil && len(c.Fields) == 1 {
		s.lastLabel = labels[0]
		s.lastStamp, s.lastReason = stamp, why
	}
	return stamp, why, err
}

func streamTimeValue(labels []string, yearFirst bool) (timeValue, bool) {
	if len(labels) == 1 && len(labels[0]) == 14 && !yearFirst {
		// Barcelona road-state files encode the full local clock in one
		// compact field. Its label supplies no UTC offset.
		if _, ok := timeDigits(labels[0][8:], 6, 6); ok {
			t, err := time.Parse("20060102150405", labels[0])
			return timeValue{t: t, grain: "hour"}, err == nil && t.Year() > 0
		}
	}
	if yearFirst != (len(labels[0]) == 4) && (yearFirst || len(labels) > 1) {
		return timeValue{}, false
	}
	return timeParts(labels)
}

func (s *streamInput) resolveTime(labels []string, q Request) (Stamp, string, error) {
	c := s.side.Time
	v, ok := streamTimeValue(labels, s.yearFirst)
	if !ok {
		return Stamp{}, "invalid", nil
	}
	if slices.Index(grains, v.grain) < slices.Index(grains, q.Grain) {
		return Stamp{}, "", fail("insufficient_precision", "cannot join "+v.grain+" labels at "+q.Grain+" precision")
	}
	if c.Kind == "" || slices.Index(grains, v.grain) < slices.Index(grains, c.Kind) {
		c.Kind = v.grain
	}
	if v.grain == "hour" {
		if v.offset || !v.t.Equal(v.t.Truncate(24*time.Hour)) {
			s.midnightOnly = false
		}
		if !v.offset {
			if q.Left.SourceTimezone == "" {
				return Stamp{}, "", invalid("floating streamed timestamps require source_timezone on the corresponding input")
			}
			if s.dateLabels {
				return Stamp{At: time.Date(v.t.Year(), v.t.Month(), v.t.Day(), 0, 0, 0, 0, s.source), Grain: "day"}, "", nil
			}
			wall, ok := timeWallHour(v.t, s.source)
			if !ok {
				return Stamp{}, "invalid", nil
			}
			v.t = wall
		}
	} else {
		v.t = time.Date(v.t.Year(), v.t.Month(), v.t.Day(), 0, 0, 0, 0, s.source)
	}
	return Stamp{At: v.t, Grain: v.grain}, "", nil
}
