"""Synthetic gap, integrity and overlap tests. Run with unittest discover -s scripts."""
import csv
from datetime import datetime
import io
import json
from pathlib import Path
import tempfile
import unittest

try:
    import duckdb
except ImportError:
    duckdb = None

if __package__:
    from . import research_bicing as bike
else:
    import research_bicing as bike


class LedgerTests(unittest.TestCase):
    def test_partial_hour_rejected(self):
        with self.assertRaisesRegex(ValueError, "partial hour"):
            bike.utc("2025-11-01T01:03:00Z")

    def test_manifest_digest(self):
        with tempfile.TemporaryDirectory() as tmp:
            sample = Path(tmp) / "manifest.json"
            sample.write_bytes(b"012345")
            pin = bike.digest(sample)
            sample.write_bytes(b"123450")
            with self.assertRaisesRegex(ValueError, "SHA-256 mismatch"):
                bike.secondary(Path(tmp), pin, {})

    def test_listed_missing_file(self):
        with tempfile.TemporaryDirectory() as tmp:
            base = Path(tmp)
            (base / "raw").mkdir()
            inputs = []
            for year in (2024, 2025):
                f = base / "raw" / f"{year}.json"
                f.write_text(json.dumps([{"name": f"{year}11-bicing-stats.parquet", "size": 1}]))
                inputs.append(dict(file=f.name, bytes=f.stat().st_size, sha256=bike.digest(f),
                                   url=f"https://data.citybik.es/dumps/by-network/{year}/"))
            manifest = base / "manifest.json"
            manifest.write_text(json.dumps(dict(schema="bicing-secondary-inputs/v1",
                                                attribution=bike.ATTRIBUTION, inputs=inputs)))
            with self.assertRaisesRegex(ValueError, "incomplete coverage"):
                bike.secondary(base, bike.digest(manifest), {datetime(2025, 11, 1)})

    def test_fall_back_and_month_edge(self):
        first = datetime(2025, 10, 26, 0)
        second = first + bike.HOUR
        november = datetime(2025, 10, 31, 23)
        absent = datetime(2024, 1, 21, 1)
        missing = {first: ("a", "2025-10"), second: ("b", "2025-10"),
                   november: ("c", "2025-11"), absent: ("d", "2024-01")}
        filename = "202510-bicing-stats.parquet"
        with tempfile.TemporaryDirectory() as tmp:
            dest = Path(tmp) / "hours.csv"
            result = bike.write_hours(dest, missing, [filename],
                                      {second: [1, 1, 0], november: [3, 1, 1]})
            with dest.open(newline="") as src:
                rows = list(csv.DictReader(src))
        self.assertEqual(result["2025-10"]["gap_hours"], 2)
        self.assertEqual(rows[0]["reason"], "no_secondary_archive")
        self.assertEqual(rows[0]["citybikes_events"], "")
        self.assertEqual(rows[1]["reason"], "no_secondary_events")
        self.assertEqual(rows[2]["citybikes_stations_span30"], "0")
        self.assertEqual(rows[3]["month"], "2025-11")
        self.assertEqual(rows[3]["source_file"], filename)


@unittest.skipUnless(duckdb, "DuckDB required to rebuild the secondary layer")
class ArchiveTests(unittest.TestCase):
    def setUp(self):
        self.db = duckdb.connect()
        self.addCleanup(self.db.close)
        self.db.execute("CREATE TABLE gaps (h TIMESTAMP)")
        self.db.execute("INSERT INTO gaps VALUES ('2025-11-01 09:00:00')")
        self.db.execute("""CREATE TABLE events (
            sid INTEGER, ts TIMESTAMP, lat DOUBLE, lon DOUBLE, bikes INTEGER, online BOOLEAN)""")

    def test_quarantine_and_spans(self):
        self.db.execute("""INSERT INTO events VALUES
            (1, '2025-11-01 09:00:00', 41.3, 2.2, 0, true),
            (1, '2025-11-01 09:30:00', 41.3, 2.2, 6, true),
            (2, '2025-11-01 09:29:59', 41.3, 2.2, 0, true),
            (2, '2025-11-01 09:29:59', 41.3, 2.2, 1, true),
            (3, '2025-11-01 09:00:00', 41.3, 2.2, 2, true),
            (3, '2025-11-01 09:31:00', 41.3, 2.3, 1, true),
            (4, '2025-11-01 09:00:00', 41.3, 2.2, 4, true),
            (4, '2025-11-01 09:12:00', 41.3, 2.2, 0, false),
            (4, '2025-11-01 09:31:00', 41.3, 2.2, 0, true),
            (5, '2025-11-01 09:00:00', 41.3, 2.2, 4, true),
            (5, '2025-11-01 09:29:59', 41.3, 2.2, 4, true),
            (5, '2025-11-01 10:00:00', 41.3, 2.2, 5, true)
        """)
        output = io.StringIO()
        h = datetime(2025, 11, 1, 9)
        result = {}
        excluded = bike.extract(self.db, {h: ("token", "2025-11")}, csv.writer(output), result)
        self.assertEqual(result[h], [4, 2, 1])
        self.assertEqual(excluded, 3)
        output.seek(0)
        rows = list(csv.reader(output))
        self.assertEqual(rows[0][-3:], ["0", "6", "1800"])
        self.assertEqual(rows[1][-3:], ["4", "4", "1799"])

    def test_citybikes_id_and_stock_must_agree(self):
        with tempfile.TemporaryDirectory() as tmp:
            for index, (uid, stock) in enumerate([(1, 0), (2, 0), (1, 1)]):
                sample = Path(tmp) / f"202511-{index}.parquet"
                self.db.execute("""
                    COPY (SELECT 'bicing' AS tag, '1' AS nuid, 41.3 AS latitude,
                          2.2 AS longitude, ? AS bikes, TIMESTAMP '2025-11-02' AS timestamp,
                          json_object('online',true,'uid',?,'normal_bikes',0,'ebikes',0) AS extra)
                    TO ? (FORMAT PARQUET)
                """, [stock, uid, str(sample)])
                if index == 0:
                    self.assertEqual(bike.select_events(self.db, sample), 1)
                else:
                    with self.assertRaisesRegex(ValueError, "invalid Bicing events"):
                        bike.select_events(self.db, sample)

    def test_shift_control_rejects_bad_offset(self):
        self.db.execute("""
            CREATE TABLE status AS
            SELECT 1 AS sid, x*3600 AS updated, x*3600 AS reported, true AS service,
                   x AS bikes FROM range(1,7) AS r(x)
        """)
        self.db.execute("""
            INSERT INTO events SELECT 1, make_timestamp(x*3600000000), 41.3, 2.2, x, true
            FROM range(1,7) AS r(x)
        """)
        self.assertEqual(bike.controls(self.db)[0]["equal_stock"], 6)
        self.db.execute("UPDATE events SET ts=ts+INTERVAL 1 HOUR")
        with self.assertRaisesRegex(ValueError, "UTC overlap"):
            bike.controls(self.db)

    def test_unmatched_clock_fails(self):
        self.db.execute("""CREATE TABLE status (
            sid INTEGER, updated BIGINT, reported BIGINT, service BOOLEAN, bikes INTEGER)""")
        self.db.execute("INSERT INTO events VALUES (1,'2025-11-01 09:00:00',41.3,2.2,3,true)")
        with self.assertRaisesRegex(ValueError, "UTC overlap"):
            bike.controls(self.db)


if __name__ == "__main__":
    unittest.main()
