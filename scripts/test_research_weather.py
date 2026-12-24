"""Synthetic tests and optional byte-exact replay for the private weather audit."""

import csv
from decimal import Decimal as D
import datetime as dt
import hashlib
import io
import json
import os
from pathlib import Path
import tempfile
import unittest

if __package__:
    from . import research_weather as w
else:
    import research_weather as w


AT = dt.datetime(2024, 1, 1, tzinfo=w.UTC)
ROW = dict(codi_estacio="D5", codi_variable="35", codi_base="SH",
           data_lectura="2024-01-01T00:00:00.000", valor_lectura="0")
DAY = dict(codi_estacio="D5", codi_variable="1300", data_lectura="2024-01-01T00:00:00.000",
           estat="Representatiu", unitat="mm", valor="0")


class WeatherTests(unittest.TestCase):
    def test_exact_rain_and_ties_at_daily_temperature_precision(self):
        slots = {i: (D(0), "U") for i in range(48)}
        self.assertEqual(w.check_day(slots, DAY, "35"), "consistent")
        slots[0] = D("0.1"), "T"
        self.assertEqual(w.check_day(slots, DAY, "35"), "mismatch")
        reference = dict(DAY, unitat="°C")
        for value in ("2.4", "-2.4"):
            slots[0] = D(value), "T"
            self.assertEqual(w.check_day(slots, reference, "32"), "consistent")
        slots[0] = D("2.5"), "T"
        self.assertEqual(w.check_day(slots, reference, "32"), "mismatch")

    def test_missing_slot_flag_or_wrong_unit(self):
        slots = {i: (D("0"), "U") for i in range(48)}
        self.assertEqual(w.check_day(slots, None, "35"), "unconfirmed")
        self.assertEqual(w.check_day(slots, dict(DAY, estat=None), "35"), "unconfirmed")
        self.assertEqual(w.check_day(slots, dict(DAY, unitat="cm"), "35"), "wrong_unit")
        self.assertEqual(w.check_day(slots, dict(DAY, valor="NaN"), "35"), "invalid_value")
        slots[5] = None, "N"
        self.assertEqual(w.check_day(slots, DAY, "35"), "incomplete")
        del slots[5]
        self.assertEqual(w.check_day(slots, DAY, "35"), "incomplete")

    def test_non_numeric_negative_rain_and_rejected_flags(self):
        for row in [dict(ROW, valor_lectura=v) for v in ("NaN", "-0.1", "0.05", "", "inf", None)] + [
                dict(ROW, codi_estat="N")]:
            table = {}
            w.load_half_hours(table, [row], "2024-01")
            self.assertIsNone(table[AT.date(), "D5", "35"][0][0])

    def test_malformed_and_duplicate_rows_fail_closed(self):
        for rows in ([ROW, ROW], [dict(ROW, codi_base="HO")], [dict(ROW, codi_estat="Q")],
                     [dict(ROW, data_lectura="2024-01-01T00:01:00")],
                     [dict(ROW, data_lectura="2024-01-01T00:00:00+01:00")],
                     [dict(ROW, codi_estacio="X2")], [dict(ROW, codi_variable="99")]):
            with self.assertRaises(ValueError):
                w.load_half_hours({}, rows, "2024-01")
        with self.assertRaises(ValueError):
            w.daily_records([DAY, DAY])
        with self.assertRaises(ValueError):
            w.load_half_hours({}, [ROW], "2024-02")
        with self.assertRaises(ValueError):
            w.load_half_hours({}, [ROW])

    def test_pending_values_are_never_validated_and_rain_keeps_zero(self):
        table = {}
        for v in ("32", "35"):
            w.load_half_hours(table, [dict(ROW, codi_variable=v),
                                      dict(ROW, codi_variable=v, codi_estat="T",
                                           data_lectura="2024-01-01T00:30:00")], "2024-01")
        original = dict(D5_temperature_c="", D5_rain_mm="")
        unsupported = w.station_hour(AT, "D5", table, set(), original)
        self.assertEqual(unsupported["D5_quality"], "numeric_only")
        self.assertIsNone(unsupported["D5_rain_mm"])
        self.assertEqual(unsupported["D5_numeric_rain_mm"], 0)
        checked = w.station_hour(AT, "D5", table, set(table), original)
        self.assertEqual(checked["D5_quality"], "daily_consistent")
        self.assertEqual(checked["D5_rain_mm_flags"], "UT")
        self.assertEqual(checked["D5_rain_mm"], 0)

    def test_strict_is_preserved_when_daily_is_missing(self):
        table = {(AT.date(), "D5", v): {0: (D("1.2"), "V"), 1: (D("0.1"), "V")} for v in ("32", "35")}
        original = dict(D5_temperature_c="0.65", D5_rain_mm="1.3")
        fields = w.station_hour(AT, "D5", table, set(), original)
        self.assertEqual(fields["D5_quality"], "validated")
        with self.assertRaises(ValueError):
            w.station_hour(AT, "D5", table, set(), dict(original, D5_rain_mm="1.2"))

    def test_missing_is_unknown_and_port_does_not_replace_xema(self):
        original = dict(hour_id="abc", both_networks_reporting_citywide=1, xema_complete=0, wet="")
        original.update({f"{s}_{k}": "" for s in w.STATIONS for k in ("temperature_c", "rain_mm")})
        row = w.hourly_record(original, AT, {}, set(), {AT: (D(18), D("0.3"))})
        self.assertIsNone(row["observed_wet"])
        self.assertEqual(row["observed_or_port"], 1)
        self.assertEqual(row["numeric_any"], 0)
        self.assertEqual(row["observed_any"], 0)
        self.assertEqual(row["port_quality"], "unflagged")

    def test_madrid_transition_keeps_distinct_utc_slots(self):
        first = dt.datetime(2024, 10, 27, tzinfo=w.UTC)
        second = first + w.HOUR
        self.assertEqual(first.astimezone(w.ZONE).hour, second.astimezone(w.ZONE).hour)
        table = {}
        for at in (first, second):
            w.load_half_hours(table, [dict(ROW, data_lectura=at.replace(tzinfo=None).isoformat())],
                              "2024-10")
        self.assertEqual(list(table[first.date(), "D5", "35"]), [0, 2])
        self.assertEqual(w.local_month(w.START), "2024-01")
        self.assertEqual(w.local_month(w.END - w.HOUR), "2025-12")

    def test_port_end_labels_and_off_grid_quarantine(self):
        f = io.StringIO()
        out = csv.writer(f)
        out.writerow(["TIMESTAMP", "TEM_Avg", "PLU_Tot"])
        start = dt.datetime(2025, 2, 7, 9)
        for minutes in (1, *range(10, 180, 10)):
            out.writerow([start + dt.timedelta(minutes=minutes), "11", "0.1"])
        at = (start + w.HOUR).replace(tzinfo=w.UTC)
        self.assertEqual(w.port_hours(f.getvalue().encode()), {at: (D("11"), D("0.6"))})
        out.writerow([start + dt.timedelta(minutes=170), "11", "0.1"])
        with self.assertRaises(ValueError):
            w.port_hours(f.getvalue().encode())

    def test_digest_mismatch_and_symlink(self):
        with tempfile.TemporaryDirectory() as tmp:
            file = Path(tmp) / "input"
            raw = b"abc"
            file.write_bytes(raw)
            pin = dict(sha256=hashlib.sha256(raw).hexdigest())
            self.assertEqual(w.verified(file, pin), raw)
            link = Path(tmp) / "alias"
            link.symlink_to(file)
            with self.assertRaises(ValueError):
                w.verified(link, pin)
            file.write_bytes(b"xyz")
            with self.assertRaises(ValueError):
                w.verified(file, pin)


@unittest.skipUnless(os.getenv("CIVIC_RESEARCH_BASELINE") and os.getenv("CIVIC_RESEARCH_WEATHER"),
                     "supply the private research archives")
class ReferenceTests(unittest.TestCase):
    def test_replay(self):
        base = Path(os.environ["CIVIC_RESEARCH_BASELINE"])
        inputs = Path(os.environ["CIVIC_RESEARCH_WEATHER"])
        pin = "f0af09ffe19f789b7e6523e4f2d5ad2ab88c71991b4f05fe4d9b587e47248ce8"
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "test"
            with self.assertRaises(ValueError):
                w.replay(base, inputs, out, "0" * 64)
            self.assertFalse(out.exists())
            w.replay(base, inputs, out, pin)
            with self.assertRaises(ValueError):
                w.replay(base, inputs, out, pin)
            for name in ("hourly.csv", "monthly.csv", "daily_checks.csv", "summary.json"):
                self.assertEqual((out / name).read_bytes(), (inputs / name).read_bytes())
            stats = json.loads((out / "summary.json").read_bytes())["totals"]
            self.assertEqual((stats["hours"], stats["xema_complete"], stats["observed_complete"],
                              stats["port_complete"]), (17544, 4004, 15015, 7859))
            with (out / "hourly.csv").open(newline="") as f:
                rows = list(csv.DictReader(f))
            self.assertEqual(len({r["hour_id"] for r in rows}), 17544)
            sample, = [r for r in rows if r["utc"] == "2025-04-26T19:00:00Z"]
            self.assertEqual(D(sample["port_temperature_c"]), D("14.705"))
            self.assertEqual(D(sample["port_rain_mm"]), D("3.8"))


if __name__ == "__main__":
    unittest.main()
