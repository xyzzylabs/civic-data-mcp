"""Use a disposable index so private-data checks never stage real inputs."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]


class PublicIndex(unittest.TestCase):
    def test_staged_bytes_and_force_added_paths(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            check = [sys.executable, "-B", ROOT / "scripts/check_public.py"]
            subprocess.run(["git", "init", "-q"], cwd=root, check=True)
            (root / ".gitignore").write_bytes((ROOT / ".gitignore").read_bytes())
            sample = root / "example.json"
            sample.write_text('{"schema":"civic-research/v1"}')
            subprocess.run(["git", "add", ".gitignore", sample.name], cwd=root, check=True)
            subprocess.run(check, cwd=root, check=True)

            blocked = {
                "notes.json": {"schema": "research-partitions/v1"},
                "other.json": {"schema": "measurement-rehearsal/v1"},
                "release.json": {"view_sha256": "a", "mapping_sha256": "b"},
                "dummy.key": {},
                "exports/rows.ndjson": {},
                "nested/view/index.json": {},
            }
            for name, value in blocked.items():
                path = root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(json.dumps(value))
                subprocess.run(["git", "add", "-f", name], cwd=root, check=True)
                path.write_text("{}")
            run = subprocess.run(check, cwd=root, capture_output=True, text=True)
            self.assertEqual(run.returncode, 1)
            for name in blocked:
                self.assertIn(name, run.stderr)
            self.assertNotIn("example.json", run.stderr)
            for name in ("dummy.key", "exports/rows.ndjson", "nested/view/index.json"):
                subprocess.run(["git", "check-ignore", "--no-index", "-q", name], cwd=root, check=True)
