"""Exercise the converter through stdin and stdout using synthetic records."""

import json
from pathlib import Path
import subprocess
import sys
import unittest


SCRIPT = Path(__file__).with_name("check.py")
SAMPLE = b'{"id":"x","roster":"ABC","rows":[["A",0,1],["C",1,0],["A",0,1]]}\n'
EXPECTED = b'{"schema":"paired_mask/v1","id":"x","roster":"ABC","before":"1??","after":"??0"}\n'


def run_stream(data, *args):
    return subprocess.run([sys.executable, "-B", SCRIPT, *args], input=data,
                          capture_output=True, timeout=10)


def record(**fields):
    obj = {"id": "sample", "roster": "ABC", "rows": []}
    obj.update(fields)
    return (json.dumps(obj) + "\n").encode()


class PairedStream(unittest.TestCase):
    def assert_rejected(self, data, *args):
        run = run_stream(data, *args)
        self.assertEqual((run.returncode, run.stdout, run.stderr), (1, b"", b""))

    def test_exact_output_and_duplicates(self):
        run = run_stream(SAMPLE)
        self.assertEqual((run.returncode, run.stdout, run.stderr), (0, EXPECTED, b""))

    def test_boundaries_and_periods(self):
        name = "a" + "0_" * 15 + "z"
        full = record(id=name, roster="ABCDEFGH", rows=[["H", 1, 1], ["H", 0, 0]] * 32)
        run = run_stream(full + record(roster="H") + record(roster="ACH", rows=[["C", 0, 0]]))
        self.assertEqual(run.returncode, 0)
        data = [json.loads(line) for line in run.stdout.splitlines()]
        self.assertEqual([(r["before"], r["after"]) for r in data],
                         [("???????0", "???????1"), ("?", "?"), ("?0?", "???")])

    def test_stream_order_and_isolation(self):
        run = run_stream(SAMPLE * 513)
        self.assertEqual((run.returncode, run.stdout), (0, EXPECTED * 513))
        run = run_stream(SAMPLE + b"bad\n" + SAMPLE)
        self.assertEqual((run.returncode, run.stdout, run.stderr), (1, EXPECTED, b""))

    def test_conflicts_and_invalid_triples(self):
        self.assert_rejected(record(rows=[["A", 0, 0], ["B", 1, 0], ["A", 0, 1]]))
        for row in (None, {}, "A01", [], ["A", 1], ["A", 0, 1, 0], ["D", 1, 1],
                    ["AB", 0, 1], ["", 0, 1], [[], 1, 0], [1, 0, 1]):
            with self.subTest(row=row):
                self.assert_rejected(record(rows=[row]))
        for bad in (False, True, 0.0, 1.0, -1, 2, "0", None):
            with self.subTest(value=bad):
                self.assert_rejected(record(rows=[["A", bad, 1]]))
                self.assert_rejected(record(rows=[["A", 0, bad]]))

    def test_invalid_shapes_and_lengths(self):
        for key, values in (
            ("id", ("", "X", "0a", "x\n", "a" * 33, "é", None)),
            ("roster", ("", "AA", "BA", "I", "ABCDEFGHI", "a", ["A"])),
            ("rows", (None, {}, "[]", [["A", 0, 1]] * 65)),
        ):
            for value in values:
                with self.subTest(key=key, value=value):
                    self.assert_rejected(record(**{key: value}))

    def test_strict_json_and_no_arguments(self):
        for data in (b"\n", b"\xff\n", b"[]", b"null", b'{"id":"x","roster":"A"}',
                     b'{"id":"x","\\u0069d":"x","roster":"A","rows":[]}',
                     record(extra=1), SAMPLE.rstrip() + b" trailing"):
            with self.subTest(data=data):
                self.assert_rejected(data)
        self.assert_rejected(SAMPLE, "unexpected")


if __name__ == "__main__":
    unittest.main()
