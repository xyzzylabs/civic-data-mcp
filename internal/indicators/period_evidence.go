package indicators

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

var (
	wholeCount = regexp.MustCompile("^[0-9]+$")
	dotCount   = regexp.MustCompile("^[1-9][0-9]{0,2}([.][0-9]{3})+$")
	commaCount = regexp.MustCompile("^[1-9][0-9]{0,2}(,[0-9]{3})+$")
)

// A JSON number always has JSON syntax, even on a localized portal.
// Do not guess whether a period in a string denotes a decimal point.
func countText(s, grouping string, text bool) (string, bool) {
	if wholeCount.MatchString(s) {
		return s, true
	}
	if text && grouping == "dot" && dotCount.MatchString(s) {
		return strings.ReplaceAll(s, ".", ""), true
	}
	if text && grouping == "comma" && commaCount.MatchString(s) {
		return strings.ReplaceAll(s, ",", ""), true
	}
	return "", false
}

type PeriodWindow struct {
	First   string `json:"first,omitempty"`
	Last    string `json:"last,omitempty"`
	Count   int    `json:"periods"`
	Invalid int    `json:"invalid_period_keys"`
	Later   int    `json:"periods_after_other_end"`
	Keys    int    `json:"keys_after_other_end"`
	Usable  int    `json:"usable_after_other_end"`
}
type PeriodEvidence struct {
	Grain  string       `json:"grain"`
	Status string       `json:"status"`
	Reason string       `json:"reason,omitempty"`
	Left   PeriodWindow `json:"left"`
	Right  PeriodWindow `json:"right"`
	Shared int          `json:"shared_periods"`
	Note   string       `json:"note"`
}

type periodCount struct{ keys, usable int }

// Keys are encoded once by valueIndex.add. Parse a separate period for
// coverage only. "01" and "1" still differ for exact value equality.
func indexPeriods(v *valueIndex, year, month int, labels map[string]int, window *PeriodWindow) map[string]periodCount {
	periods := map[string]periodCount{}
	for key, value := range v.cells {
		var parts []string
		if json.Unmarshal([]byte(key), &parts) != nil || year >= len(parts) || month >= len(parts) {
			window.Invalid++
			continue
		}
		stamp, ok := periodStamp(parts, year, month, labels)
		if !ok {
			window.Invalid++
			continue
		}
		if stamp < window.First || window.First == "" {
			window.First = stamp
		}
		window.Last = max(window.Last, stamp)
		c := periods[stamp]
		c.keys++
		if value != "" {
			c.usable++
		}
		periods[stamp] = c
	}
	window.Count = len(periods)
	return periods
}

func laterPeriods(out *PeriodWindow, periods map[string]periodCount, end string) {
	for s, c := range periods {
		if end != "" && s > end {
			out.Later++
			out.Keys += c.keys
			out.Usable += c.usable
		}
	}
}

func comparePeriods(a, b *valueIndex, keys []ValueKey, link *Freshness) (*PeriodEvidence, error) {
	year, month := -1, -1
	for i, k := range keys {
		if err := validateMonthEnds(k.Period, k.MonthEnds); err != nil {
			return nil, err
		}
		if k.Period == "" {
			continue
		}
		switch {
		case k.Period == "year" && year < 0 && !k.Municipality:
			year = i
		case k.Period == "month" && month < 0 && !k.Municipality:
			month = i
		default:
			return nil, invalid("period keys require one year and at most one month, separate from municipality")
		}
	}
	if year < 0 {
		if month >= 0 {
			return nil, invalid("a month requires a year key")
		}
		return nil, nil
	}
	e := &PeriodEvidence{Grain: "year", Status: "unknown", Note: "Coverage of the supplied queries only. Check matching scope, definitions and publication policy. Period membership includes flagged and missing values. An equal end does not imply equal coverage or values."}
	var labels map[string]int
	if month >= 0 {
		labels = keys[month].MonthEnds
		e.Grain = "month"
	}
	x, y := indexPeriods(a, year, month, labels, &e.Left), indexPeriods(b, year, month, labels, &e.Right)
	for k := range x {
		if _, ok := y[k]; ok {
			e.Shared++
		}
	}
	laterPeriods(&e.Left, x, e.Right.Last)
	laterPeriods(&e.Right, y, e.Left.Last)
	switch {
	case a.Offset != 0 || b.Offset != 0 || a.More || b.More:
		e.Reason = "partial_query"
	case a.NoKey+b.NoKey+a.Duplicates+b.Duplicates+e.Left.Invalid+e.Right.Invalid != 0:
		e.Reason = "ambiguous_keys"
	case len(a.Pages) == 0 || len(b.Pages) == 0 || a.Pages[0].AccessDate == "" || a.Pages[0].AccessDate != b.Pages[0].AccessDate:
		e.Reason = "different_access_days"
	case link == nil || (link.Downstream != "left" && link.Downstream != "right") || link.Reason == "reference_on_other_resource" || link.Reason == "missing_or_conflicting_metadata":
		e.Reason = "unverified_link"
	case e.Shared == 0:
		e.Reason = "no_shared_periods"
	case !usableOverlap(a, b):
		e.Reason = "no_usable_common_keys"
	default:
		original, copy := e.Right, e.Left
		if link.Downstream == "right" {
			original, copy = copy, original
		}
		switch {
		case original.Last == copy.Last:
			e.Status = "same_period_end"
		case original.Last < copy.Last:
			e.Status = "downstream_extends_further"
		case original.Usable == 0:
			e.Reason = "no_usable_later_values"
		default:
			e.Status = "downstream_coverage_lag"
		}
	}
	return e, nil
}

func usableOverlap(a, b *valueIndex) bool {
	for k, v := range a.cells {
		if v != "" && b.cells[k] != "" {
			return true
		}
	}
	return false
}

func validateMonthEnds(period string, labels map[string]int) error {
	if labels != nil {
		if period != "month" || len(labels) == 0 || len(labels) > 48 {
			return invalid("supply 1..48 exact month_ends labels on a month key")
		}
		for label, n := range labels {
			if !clean(label) || len(label) > 100 || n < 1 || n > 12 {
				return invalid("expected nonblank period labels mapped to months 1..12")
			}
		}
	}
	return nil
}

func periodStamp(parts []string, year, month int, labels map[string]int) (string, bool) {
	if year < 0 || year >= len(parts) || month >= len(parts) {
		return "", false
	}
	stamp := parts[year]
	if len(stamp) != 4 || !wholeCount.MatchString(stamp) || stamp == "0000" {
		return "", false
	}
	if month >= 0 {
		m := parts[month]
		if labels != nil {
			m = strconv.Itoa(labels[m])
		}
		n, err := strconv.Atoi(m)
		if err != nil || len(m) > 2 || !wholeCount.MatchString(m) || n < 1 || n > 12 {
			return "", false
		}
		if len(m) == 1 {
			m = "0" + m
		}
		stamp += "-" + m
	}
	return stamp, true
}
