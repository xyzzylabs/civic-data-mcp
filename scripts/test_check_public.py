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

            fixture = Path("examples/research-handoff")
            (root / fixture).mkdir(parents=True)
            for name in ("manifest.json", "receipt.json"):
                (root / fixture / name).write_bytes((ROOT / fixture / name).read_bytes())
            subprocess.run(["git", "add", str(fixture)], cwd=root, check=True)
            subprocess.run(check, cwd=root, check=True)
            for cmd in ("civic-temporal-audit", "civic-clock-audit"):
                dest = Path("cmd") / cmd / "testdata"
                (root / dest).mkdir(parents=True)
                for source in (ROOT / dest).iterdir():
                    (root / dest / source.name).write_bytes(source.read_bytes())
                subprocess.run(["git", "add", str(dest)], cwd=root, check=True)
            subprocess.run(check, cwd=root, check=True)
            pins = Path("examples/audit-consumer/pins.json")
            (root / pins).parent.mkdir(parents=True)
            (root / pins).write_bytes((ROOT / pins).read_bytes())
            subprocess.run(["git", "add", str(pins)], cwd=root, check=True)
            subprocess.run(check, cwd=root, check=True)
            blocked = {
                str(pins): {},
                "summary-copy.json": {"schema": "civic-audit-example/v1"},
                "availability.json": {"schema": "bcn-availability/v2"},
                "sample-manifest.json": {"schema": "resource-index/v1", "catalogs": [{"id": "spatial-samples"}]},
                "clock-copy.json": {"schema": "civic-clock-audit/v1"},
                "coverage-copy.json": {"schema": "civic-temporal-audit/v1"},
                "cmd/civic-temporal-audit/testdata/rows.txt": {},
                "cmd/civic-clock-audit/testdata/extra.txt": {},
                "cmd/civic-clock-audit/testdata/positive.json": {"schema": "civic-clock-audit/v1"},
                "unreviewed.csv": {},
                "handoff.json": {"schema": "civic-source-handoff/v1"},
                "examples/research-handoff/manifest.json": {"schema": "civic-source-package/v1"},
                "examples/research-handoff/receipt.json": {"schema": "civic-source-handoff/v1"},
                "copied.json": {"schema": "archive-permissions/v1"},
                "decision.json": {"case_id": "case", "archive": "archive", "document_sha256": "a", "status": "draft"},
                "check.json": {"record": {"case_id": "case", "archive": "archive", "document_sha256": "a", "status": "draft"}},
                "nested/archive-permissions/letter.doc": {},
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
            for name in ("nested/archive-permissions/letter.doc", "dummy.key", "exports/rows.ndjson", "nested/view/index.json"):
                subprocess.run(["git", "check-ignore", "--no-index", "-q", name], cwd=root, check=True)
