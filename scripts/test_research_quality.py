import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import tempfile
import unittest

if __package__:
    from . import research_quality as audit
else:
    import research_quality as audit


class QualityTests(unittest.TestCase):
    def test_duplicates(self):
        for columns in (("hour",), ("hour", "district")):
            with self.assertRaises(ValueError):
                audit.keyed([dict(hour="one", district="02")] * 2, *columns)

    def test_repeated_hour(self):
        periods = dict(gaps=[dict(from_utc="2025-10-26T00:00:00Z", until_utc="2025-10-26T02:00:00Z")])
        clocks = [dt.datetime.fromisoformat(t.replace("Z", "+00:00")).astimezone(audit.ZONE)
                  for t in sorted(audit.gaps(periods))]
        self.assertEqual([(t.hour, t.fold) for t in clocks], [(2, 0), (2, 1)])
        periods["gaps"] *= 2
        with self.assertRaises(ValueError):
            audit.gaps(periods)

    def test_model_missing_and_changed_bytes(self):
        raw = b"-END HEADER-\nYEAR,MO,DY,HR,T2M,PRECTOTCORR\n2024,1,1,0,-999,0.0\n"
        export = (b"utc,power_temperature_c,power_rain_mm,source_month\n"
                  b"2024-01-01T00:00:00Z,,0.00,2024-01\n")
        with tempfile.TemporaryDirectory() as work:
            folder = Path(work)
            source = folder/"2024-01.csv"
            source.write_bytes(raw)
            plan = [dict(month="2024-01", sha256=hashlib.sha256(raw).hexdigest())]
            self.assertEqual(len(audit.power_series(folder, plan, export)), 1)
            with self.assertRaises(ValueError):
                audit.power_series(folder, plan, export.replace(b",,", b",0,"))
            source.write_bytes(raw+b" ")
            with self.assertRaises(ValueError):
                audit.power_series(folder, plan, export)

    @unittest.skipUnless(os.getenv("CIVIC_RESEARCH_BASELINE") and os.getenv("CIVIC_QUALITY_STORE"),
                         "set private P0 and quality store paths")
    def test_full_join(self):
        root = Path(os.environ["CIVIC_QUALITY_STORE"])
        base = Path(os.environ["CIVIC_RESEARCH_BASELINE"])
        inputs = Path(audit.__file__).resolve().parents[1]/"examples"/"research"
        doc, rows, points = audit.aggregate(base, root.parent, inputs)
        pin = json.loads((root/"query.json").read_text())["quality_sha256"]
        self.assertEqual(doc, json.loads(audit.read(root/"quality"/(pin+".json"), pin)))
        self.assertEqual((len(points), len(rows)), (1875, 17544))
        self.assertEqual(sum(r["both_usable_cells"] for r in rows), 9262656)
        self.assertEqual(sum(r["secondary_with_noise_cells"] or 0 for r in rows), 592893)
        for r in rows:
            if r["secondary_with_noise_cells"] != "":
                self.assertEqual(r["both_usable_cells"], 0)
                self.assertEqual(r["municipal_bicing_reporting"], 0)


if __name__ == "__main__":
    unittest.main()
