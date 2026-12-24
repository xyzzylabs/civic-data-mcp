"""Test the time boundary and two-stage receipt checks independently."""

from argparse import Namespace
import contextlib
import copy
import io
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

if __package__:
    from . import research_trial as trial
else:
    import research_trial as trial


class Trial(unittest.TestCase):
    def test_lock_requires_explicit_private_plans(self):
        argv = ["research_trial.py", "lock"]
        for flag in ("bin", "out", "store", "quality", "freeze", "keys"):
            argv.extend(["--" + flag, "unused"])
        for missing, supplied in (("partitions", "windows"), ("windows", "partitions")):
            with self.subTest(missing=missing), patch("sys.argv", argv + ["--" + supplied, "unused"]):
                with contextlib.redirect_stderr(io.StringIO()) as err, self.assertRaises(SystemExit) as exc:
                    trial.main()
                self.assertEqual(exc.exception.code, 2)
                self.assertIn("--" + missing, err.getvalue())

    def setUp(self):
        self.plan = dict(schema="measurement-rehearsal/v1", freeze_sha256="b"*64,
                         windows=[dict(name="fixture", month="2024-10", offset=720, hours=25)])
        self.freeze = dict(schema="research-freeze/v1", usage="operator_rehearsal_only", cells=1875,
                           months=[dict(month="2024-10", role="development", hours=745, **{"from": 10})])

    def test_exact_last_hour(self):
        self.assertEqual(trial.select(self.plan, self.freeze)[0]["from"], 730)
        for changes in ({"offset": 721}, {"hours": 26}, {"hours": 0}, {"offset": -1},
                        {"hours": True}, {"name": "../x"}, {"name": "a/b"}, {"calendar": []}):
            broken = copy.deepcopy(self.plan)
            broken["windows"][0].update(changes)
            with self.assertRaises(ValueError):
                trial.select(broken, self.freeze)

    def test_do_not_release(self):
        for role in ("candidate", "history", "withheld", "unknown"):
            self.freeze["months"][0]["role"] = role
            with self.assertRaisesRegex(ValueError, "only development"):
                trial.select(self.plan, self.freeze)

    def test_overlap(self):
        self.plan["windows"].append(dict(name="other", month="2024-10", offset=719, hours=2))
        with self.assertRaises(ValueError):
            trial.select(self.plan, self.freeze)

    def test_digest_and_atomic_output(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp)/"release"
            with self.assertRaises(ValueError):
                with trial.publish(path) as stage:
                    trial.save(stage/"one", b"fixture")
                    trial.read(stage/"one", "0"*64)
            self.assertFalse(path.exists())
            path.mkdir()
            with self.assertRaises(ValueError):
                with trial.publish(path):
                    self.fail("overwrote a previous release")

    def test_duplicated_fields(self):
        with self.assertRaises(ValueError):
            trial.decode(b'{"role":"history","role":"development"}')

    def test_no_early_relink(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp)
            doc = dict(windows=[dict(name=x) for x in ("a", "b")])
            parts = [dict(name=x, summary_sha256=trial.save(path/(x+".json"), b"fixture")) for x in ("a", "b")]
            parts[-1]["summary_sha256"] = "0"*64
            result = dict(schema="measurement-result/v1", lock_sha256="f"*64, windows=parts,
                          paired=True, transports=["mcp", "direct"])
            pin = trial.save(path/"result.json", trial.encode(result))
            args = Namespace(result=path, result_sha256=pin, lock_sha256="f"*64)
            with patch.object(trial, "locked", return_value=doc), patch.object(trial, "execute") as external:
                with self.assertRaisesRegex(ValueError, "pin mismatch"):
                    trial.verify(args, path)
                external.assert_not_called()


if __name__ == "__main__":
    unittest.main()
