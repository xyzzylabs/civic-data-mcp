"""Run with the absolute path to the trusted temporal audit executable."""

import csv
import json
from pathlib import Path
import subprocess
import sys
import unittest
from unittest.mock import patch

import check


class PairedObservations(unittest.TestCase):
    def test_exact_cases_and_cli_digests(self):
        cmd = [sys.executable, "-B", check.__file__, CLI]
        raw = subprocess.check_output(cmd)
        self.assertEqual(raw, subprocess.check_output(cmd))
        self.assertEqual(json.loads(raw), {"schema": "civic_paired/v1", "cases": [
            {"id": "baseline", "roster": "ABCDEFGH", "before": "?10?????", "after": "?0??????",
             "audit_sha256": "4084163e2c82b007ae3e87f598fa050f3ae4d0e8fd9a5ccb598f092411dd9549"},
            {"id": "duplicate_row", "roster": "ABCDEFGH", "before": "?10?????", "after": "?0??????",
             "audit_sha256": "77ae6fc6e2c0b421260e6a37c794e4f0c921ce8cec3876f538e37d70e2c7aba4"},
            {"id": "without_a", "roster": "BCDEFGH", "before": "10?????", "after": "0??????",
             "audit_sha256": "bd6aac131a31b871c1b4cba8d205c8c8fb4c830489c765fd131ea0b6ddbb3fa9"},
        ]})

    def test_order_and_missing_evidence(self):
        data = check.CONTROL["DATA"]
        rows = list(csv.DictReader((data / "rows.txt").read_text().splitlines()))
        first, second, empty = json.loads((data / "expected.json").read_bytes())["bins"]
        # C's stale flag and B's future flag cannot transfer to their recent rows.
        for b, expected in ((first, "?10?????"), (second, "?0??????"), (empty, "????????")):
            self.assertEqual(check.project("ABCDEFGH", reversed(rows), b), expected)
        with self.assertRaises(ValueError):
            check.project("ABCDEFGH", rows, dict(first, recent_in_service=2))

    def test_each_audit_is_checked(self):
        invoke = check.CONTROL["invoke"]
        for index in range(3):
            calls = iter(range(3))

            def altered(*args):
                run = invoke(*args)
                if next(calls) == index:
                    report = json.loads(run.stdout)
                    report["bins"][2]["no_row"] -= 1
                    run.stdout = json.dumps(report).encode()
                return run

            with self.subTest(index=index), patch.dict(check.CONTROL, invoke=altered):
                with self.assertRaisesRegex(ValueError, "independent roster calculation"):
                    check.check(CLI)

    def test_relative_path_fails_without_output(self):
        run = subprocess.run([sys.executable, "-B", check.__file__, CLI.name], capture_output=True)
        self.assertEqual(run.returncode, 1)
        self.assertEqual(run.stdout, b"")


if __name__ == "__main__":
    CLI = Path(sys.argv.pop(1))
    unittest.main()
