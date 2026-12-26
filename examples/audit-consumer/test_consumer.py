"""Exercise the installed commands and the offline, report-only reader."""

import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

import consume


class AuditConsumer(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.pins = json.loads(consume.PINS.read_bytes())
        cls.samples = {}
        for case in consume.CASES:
            data = consume.inputs(case)
            cls.samples[case] = data | consume.produce(BIN, data)

    def test_two_instants_at_the_same_wall_hour(self):
        result = consume.consume("positive", self.samples["positive"], self.pins)
        self.assertEqual(result["clock_config"]["zone"], "Europe/Madrid")
        self.assertEqual(result["clock_config"]["cadence_seconds"], 3600)
        self.assertEqual(result["pairs"]["matched"], 8)
        self.assertEqual(result["pairs"]["ambiguous_matched"], 4)
        self.assertEqual(result["ambiguous_unresolved"], 0)
        self.assertEqual(result["timeline"]["missing_slots"], 0)
        self.assertEqual(result["no_row_id_bins"], 0)
        bins = result["bins"]
        self.assertEqual([b["start_local"] for b in bins[1:3]],
                         ["2024-10-27T02:00:00+02:00", "2024-10-27T02:00:00+01:00"])
        self.assertEqual([b["recent"] for b in bins], [2, 2, 2, 2])
        self.assertEqual([b["recent_in_service"] for b in bins], [2, 1, 2, 2])

    def test_edge_absence_is_outside_the_gap_count(self):
        result = consume.consume("negative", self.samples["negative"], self.pins)
        self.assertEqual(result["pairs"]["mismatched"], 1)
        self.assertEqual(result["pairs"]["ambiguous_matched"], 3)
        self.assertEqual(result["ambiguous_unresolved"], 1)
        self.assertEqual(result["timeline"]["gap_intervals"], 1)
        self.assertEqual(result["timeline"]["missing_slots"], 1)
        self.assertEqual(result["no_row_id_bins"], 2)
        self.assertEqual(result["device"]["max_observed_delay_seconds"], 31)
        bins = result["bins"]
        self.assertEqual([b["no_row"] for b in bins], [1, 0, 1, 0])
        self.assertEqual([b["interior_missing_slots"] for b in bins], [0, 0, 1, 0])
        self.assertEqual([b["stale_only"] for b in bins], [0, 1, 0, 0])
        self.assertEqual(bins[3]["uncertain_by_reason"]["missing_only"], 1)
        self.assertEqual(bins[3]["recent"], 1)
        self.assertTrue(result["limits"])

    def test_each_digest_covers_exact_bytes(self):
        data = self.samples["positive"]
        for name in data:
            with self.subTest(name=name), self.assertRaisesRegex(ValueError, "SHA-256"):
                consume.consume("positive", data | {name: data[name] + b"\n"}, self.pins)

    def test_internal_bindings_even_with_recomputed_hashes(self):
        for name, path, value in [
            ("clock.json", ("schema",), "civic-clock-audit/v2"),
            ("clock.json", ("config", "zone"), "UTC"),
            ("clock.json", ("pairs", "ambiguous_matched"), 3),
            ("clock.json", ("timeline", "missing_slots"), 1),
            ("clock.json", ("config", "cadence_seconds"), 60),
            ("clock.json", ("input_sha256",), "0" * 64),
            ("coverage.json", ("config", "max_age_seconds"), 31),
            ("coverage.json", ("rows_sha256",), "0" * 64),
            ("coverage.json", ("roster_sha256",), "0" * 64),
            ("coverage.json", ("bins", 1, "start_unix"), 0),
            ("coverage.json", ("bins", 0, "no_row"), 1),
            ("coverage.json", ("bins",), []),
        ]:
            with self.subTest(name=name, path=path):
                data = self.samples["positive"].copy()
                report = json.loads(data[name])
                field = report
                for key in path[:-1]:
                    field = field[key]
                field[path[-1]] = value
                data[name] = json.dumps(report).encode()
                with self.assertRaises(ValueError):
                    consume.consume("positive", data, {"positive": consume.hashes(data)})

    def test_replay_and_reject_mixed_reports_without_output(self):
        with tempfile.TemporaryDirectory() as tmp:
            for case, data in self.samples.items():
                with self.subTest(case=case):
                    cmd = [sys.executable, "-B", consume.__file__, case]
                    live = subprocess.check_output(cmd + ["--bin", BIN])
                    self.assertEqual(json.loads(live)["sha256"], self.pins[case])
                    replay = cmd + ["--reports", tmp]
                    for name in ("clock.json", "coverage.json"):
                        (Path(tmp) / name).write_bytes(data[name])
                    self.assertEqual(live, subprocess.check_output(replay))
                    other = "negative" if case == "positive" else "positive"
                    for bad in [self.samples[other]["clock.json"], b"x" * 65537]:
                        (Path(tmp) / "clock.json").write_bytes(bad)
                        run = subprocess.run(replay, capture_output=True)
                        self.assertEqual(run.returncode, 1)
                        self.assertEqual(run.stdout, b"")


if __name__ == "__main__":
    BIN = Path(sys.argv.pop(1)).resolve()
    unittest.main()
