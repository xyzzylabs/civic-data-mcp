"""Regression checks for the fixed, synthetic roster example."""

from hashlib import sha256
import json
from pathlib import Path
import subprocess
import sys
import unittest

import check


class RosterControl(unittest.TestCase):
    def test_exact_summary_from_cli(self):
        raw = subprocess.check_output([sys.executable, "-B", check.__file__, CLI])
        self.assertEqual(sha256(raw).hexdigest(),
                         "a4cd277fc886fc2f4bd170f992b9cdedc316d172ba199d51383fb906b65a228f")
        summary = json.loads(raw)
        schema = json.loads(Path(__file__).with_name("schema.json").read_bytes())
        self.assertEqual(set(summary), set(schema["required"]))
        self.assertEqual(summary["schema"], schema["properties"]["schema"]["const"])
        self.assertTrue(summary["missing_roster_refused"])
        for case in ("baseline", "duplicate_row", "without_a"):
            item = summary[case]
            self.assertEqual(set(item), set(schema["$defs"]["counts"]["required"]))
            self.assertEqual(item["listed"], 8)
            self.assertEqual(item["recent"], 3)
            self.assertEqual(item["recent_in_service"], 1)
        self.assertEqual(summary["duplicate_row"]["rows_read"], 16)
        self.assertEqual(summary["baseline"]["id_bins"], 24)
        self.assertEqual(summary["without_a"]["id_bins"], 21)

    def test_balanced_but_incorrect_counts_are_rejected(self):
        roster = (check.DATA / "roster.txt").read_bytes()
        rows = (check.DATA / "rows.txt").read_bytes()
        raw = (check.DATA / "expected.json").read_bytes()
        check.verify(raw, roster, rows)
        for changes in ({"listed": 8, "no_row": 0, "recent": 3},
                        {"stale_only": 0, "recent": 3},
                        {"recent_in_service": 2}):
            with self.subTest(changes=changes):
                report = json.loads(raw)
                report["bins"][0].update(changes)
                with self.assertRaises(ValueError):
                    check.verify(json.dumps(report), roster, rows)

    def test_relative_cli_is_rejected_without_a_summary(self):
        run = subprocess.run([sys.executable, "-B", check.__file__, "civic-temporal-audit"],
                             capture_output=True)
        self.assertEqual(run.returncode, 1)
        self.assertEqual(run.stdout, b"")
        self.assertIn(b"absolute path", run.stderr)


if __name__ == "__main__":
    CLI = Path(sys.argv.pop(1))
    unittest.main()
