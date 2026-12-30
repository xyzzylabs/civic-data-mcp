"""Check the Git index, including force-added files, before publishing."""
import hashlib
import json
import os
import subprocess
import sys


AUDIT_DIRS = ("cmd/civic-temporal-audit/testdata/", "cmd/civic-clock-audit/testdata/")

FIXTURES = {
    "examples/audit-consumer/pins.json": "5a2d10ab0765c728655676ca2065368ed482b4571ea0c830a4f1e313b400e876",
    "cmd/civic-temporal-audit/testdata/expected.json": "4084163e2c82b007ae3e87f598fa050f3ae4d0e8fd9a5ccb598f092411dd9549",
    "cmd/civic-temporal-audit/testdata/roster.txt": "b9abcdfcb8c2838ce6c15693a1c6743c3194a8e19f650b0eb310c8a6ca299bd2",
    "cmd/civic-temporal-audit/testdata/rows.txt": "598f4a718e57fdfcaf94e8eed9264d580bff0ab810e10198b3367fd32cd7ca95",
    "cmd/civic-clock-audit/testdata/negative.json": "eb331107fea3769b58962b695c69b23af90f4aec32d14c161be179127cc749a4",
    "cmd/civic-clock-audit/testdata/negative.txt": "6811ee5dfa6663a90cc6a5c3512f7b01e1e2daa0cc2111dfa0478eafbbb05cde",
    "cmd/civic-clock-audit/testdata/positive.json": "f6e783166a4d27d85fa6ee23783211fcf67853d79caf07aecc2d34aebcae7d9d",
    "cmd/civic-clock-audit/testdata/positive.txt": "57239d8c5ba2f32b5bd0914fe13a54bd70476520cc9ae5a40151bccb665bbc42",
    "examples/research-handoff/manifest.json": "4f2ca31bae37f370db61c51d42db0747446dad312f036e311e102f6c7bcbd325",
    "examples/research-handoff/receipt.json": "db8aa53ad89e75c9895b8ccae2c3869b7b65b6dceb318797b9f974185887fdb1",
}

OPERATOR_SCHEMAS = {
    "civic-temporal-audit/v1", "civic-clock-audit/v1", "civic-audit-example/v1",
    "civic-source-handoff/v1", "archive-permissions/v1", "civic-source-package/v1", "research-partitions/v1", "research-freeze/v1", "research-quality/v1",
    "measurement-rehearsal/v1", "measurement-lock/v1", "measurement-result/v1",
    "measurement-verification/v1", "civic-rehearsal/v1", "civic-reconciliation/v1",
    "window/v1", "bcn-availability/v1", "bcn-availability/v2", "gpkg-sample/v1", "bcn-field-audit/v1", "layer-pages/v1", "geopackage-rows/v1", "geopackage-join/v1",
}


def paths(*args):
    data = subprocess.check_output(["git", "ls-files", "-z", "--cached", *args])
    return [os.fsdecode(name) for name in data.split(b"\0") if name]


def operator_document(data):
    if not isinstance(data, dict):
        return False
    fields = {"case_id", "archive", "document_sha256", "status"}
    return (data.get("schema") in OPERATOR_SCHEMAS
            or (data.get("schema") == "resource-index/v1" and isinstance(data.get("catalogs"), list)
                and any(isinstance(c, dict) and c.get("id") in ("spatial-samples", "geopackage-layers")
                        for c in data["catalogs"]))
            or fields <= data.keys()
            or "permission_id" in data
            or (isinstance(data.get("record"), dict) and fields <= data["record"].keys())
            or {"view_sha256", "mapping_sha256"} <= data.keys()
            or {"view_sha256", "dataset_sha256", "areas", "hours"} <= data.keys()
            or {"schema", "index_id", "engine_version", "months", "cell_hours"} <= data.keys())


def main():
    if subprocess.check_output(["git", "rev-parse", "--show-prefix"]).strip():
        sys.exit("Run this check from the checkout root.")
    blocked = set(paths("--ignored", "--exclude-per-directory=.gitignore"))
    for path in paths():
        if "archive-permissions" in path.split("/"):
            blocked.add(path)
        # Only the exact synthetic bytes are allowed in the audit fixture directories.
        # Inspect the staged object even if the working copy was edited later.
        if path in FIXTURES:
            raw = subprocess.check_output(["git", "show", ":" + path])
            if hashlib.sha256(raw).hexdigest() != FIXTURES[path]:
                blocked.add(path)
            continue
        if path.startswith(AUDIT_DIRS):
            blocked.add(path)
        if path in blocked or not path.lower().endswith(".json"):
            continue
        data = json.loads(subprocess.check_output(["git", "show", ":" + path]))
        if operator_document(data):
            blocked.add(path)
    if blocked:
        for path in sorted(blocked):
            print(f"Remove private or ignored file from the index: {path!r}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
