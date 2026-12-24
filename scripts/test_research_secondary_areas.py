"""Synthetic tests of the operator-only event support tables."""

import csv
from datetime import datetime
import io
import unittest

if __package__:
    from . import research_secondary_areas as areas
else:
    import research_secondary_areas as areas


def table(columns, *data):
    stream = io.StringIO()
    csv.writer(stream).writerows([columns, *data])
    stream.seek(0)
    return stream


class TestEventAreas(unittest.TestCase):
    def setUp(self):
        self.at = datetime(2025, 10, 26, 0)
        self.expected = {"aa": (self.at, "secondary_events_only", 2, 4)}
        self.rows = [
            ("aa", sid, 41.406365, 2.144642, 2, "2025-10-26T00:01:00Z",
             "2025-10-26T00:32:00Z", 4, 3, 1860)
            for sid in (11, 12)
        ]
        self.grid = {(1714, 18336): ("01", 1), (1713, 18336): ("01", 2),
                     (1714, 18337): ("02", 1)}

    def test_radius_inclusive_and_unrounded(self):
        # Reference pair from the pinned P0 projection.
        x, y = areas.project(41.406365, 2.144642)
        self.assertAlmostEqual(x, 428506.3783704184, places=6)
        self.assertAlmostEqual(y, 4584222.000629317, places=6)
        grid = {(0, 0): ("01", 1)}
        self.assertEqual(areas.nearby(625, 125, grid), {"01": 1})
        self.assertEqual(areas.nearby(625.00001, 125, grid), {})

    def test_distinct_areas_and_cross_district_support(self):
        result = areas.support(table(areas.bike.STATIONS, *self.rows), self.expected, self.grid)
        self.assertEqual(result, {("aa", "01"): [2, 4, 3], ("aa", "02"): [2, 4, 1]})
        expected = dict(self.expected, bb=(self.at + areas.bike.HOUR, "no_secondary_archive", 0, 0))
        out = io.StringIO()
        noise = {("aa", "01"): 1, ("bb", "01"): 3}
        stats = areas.write_rows(out, {"01": 2, "02": 1, "03": 1}, expected, result, noise)
        self.assertEqual(stats, (3, 1, 3, 1, 1))
        out.seek(0)
        rows = list(csv.DictReader(out))
        self.assertEqual(len(rows), 6)
        self.assertEqual(rows[2]["stations"], "0")
        self.assertEqual(rows[2]["quality"], "no_local_secondary_events")
        self.assertEqual(rows[3]["quality"], "no_secondary_archive")
        self.assertEqual(rows[3]["cells_with_events"], "")

        self.assertEqual(rows[3]["cells_with_usable_noise"], "2")
        self.assertEqual(rows[3]["cells_with_events_and_usable_noise"], "")

    def test_same_district_different_cells(self):
        cols = ("area_id", "hour_id", "noise_usable", "bicing_reporting")
        lookup = {"a": ("01", 1), "b": ("01", 2)}
        good = [("a", "aa", "1", "0"), ("b", "aa", "0", "0")]
        noise = areas.noise_month(table(cols, *good), {"aa"}, lookup)
        self.assertEqual(noise, {("aa", "01"): 1})
        stats = areas.write_rows(io.StringIO(), {"01": 2}, self.expected,
                                 {("aa", "01"): (1, 1, 2)}, noise)
        self.assertEqual(stats, (1, 1, 1, 0, 0))
        for bad in ([good[0]], [good[0], good[0]], [("a", "aa", "1", "1"), good[1]]):
            with self.assertRaises(ValueError):
                areas.noise_month(table(cols, *bad), {"aa"}, lookup)

    def test_hour_mapping_across_fall_back(self):
        later = self.at + areas.bike.HOUR
        missing = {self.at: ("aa", "2025-10"), later: ("bb", "2025-10")}
        row = ("aa", areas.bike.stamp(self.at), "2025-10", "secondary_events_only", 4, 2, 2, "a")
        empty = ("bb", areas.bike.stamp(later), "2025-10", "no_secondary_events", "", "", "", "a")
        expected = areas.hours(table(areas.bike.HOURLY, row, empty), missing)
        self.assertEqual(expected["aa"], self.expected["aa"])
        self.assertEqual(expected["bb"][1], "no_secondary_events")
        for bad in ([row], [row, row], [row, (*empty[:4], 0, 0, 0, "a")]):
            with self.assertRaises(ValueError):
                areas.hours(table(areas.bike.HOURLY, *bad), missing)

    def test_reject_incomplete_duplicate_and_wrong_hour(self):
        first, second = self.rows
        for bad in ([first], [second, first], [first, first], [("zz", *first[1:]), second],
                    [(*first[:2], "nan", *first[3:]), second],
                    [(*first[:6], "2025-10-26T01:00:00Z", *first[7:]), second]):
            with self.assertRaises(ValueError):
                areas.support(table(areas.bike.STATIONS, *bad), self.expected, self.grid)


if __name__ == "__main__":
    unittest.main()
