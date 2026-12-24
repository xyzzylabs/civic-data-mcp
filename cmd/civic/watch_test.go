package main

import (
	"strings"
	"testing"
)

func TestWatchRailwayOperatorBounds(t *testing.T) {
	for _, args := range [][]string{
		{"watch_gtfs", "-count", "1"},
		{"-online", "-pack", "other", "watch_gtfs"},
		{"-online", "watch_gtfs", "-count", "0"},
		{"-online", "watch_gtfs", "-interval", "0s"},
		{"-online", "watch_gtfs", "-count", "2881"},
		{"-online", "watch_gtfs", "-count", "1"},
		{"-online", "watch_gtfs", "-interval", "29s"},
		{"-online", "watch_gtfs", "-interval", "25h"},
		{"-online", "watch_gtfs", "extra"},
		{"index_gtfs"},
	} {
		_, err := run(append([]string{"-store", t.TempDir()}, args...), strings.NewReader("{\"schedule_ids\":[]}"))
		if err == nil {
			t.Fatal(args)
		}
	}
}
