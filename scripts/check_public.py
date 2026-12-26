"""Check the Git index, including force-added files, before publishing."""
import hashlib
import json
import os
import subprocess
import sys


FIXTURES = {
    "examples/research-handoff/manifest.json": "4f2ca31bae37f370db61c51d42db0747446dad312f036e311e102f6c7bcbd325",
    "examples/research-handoff/receipt.json": "db8aa53ad89e75c9895b8ccae2c3869b7b65b6dceb318797b9f974185887fdb1",
}

OPERATOR_SCHEMAS = {
    "civic-source-handoff/v1", "archive-permissions/v1", "civic-source-package/v1", "research-partitions/v1", "research-freeze/v1", "research-quality/v1",
    "measurement-rehearsal/v1", "measurement-lock/v1", "measurement-result/v1",
    "measurement-verification/v1", "civic-rehearsal/v1", "civic-reconciliation/v1",
    "window/v1",
}


def paths(*args):
    data = subprocess.check_output(["git", "ls-files", "-z", "--cached", *args])
    return [os.fsdecode(name) for name in data.split(b"\0") if name]


def operator_document(data):
    if not isinstance(data, dict):
        return False
    fields = {"case_id", "archive", "document_sha256", "status"}
    return (data.get("schema") in OPERATOR_SCHEMAS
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
        if path in blocked or not path.lower().endswith(".json"):
            continue
        # Inspect the staged object even if the working copy was edited later.
        raw = subprocess.check_output(["git", "show", ":" + path])
        # Only the two exact, synthetic fixtures may carry these private schemas.
        if path in FIXTURES:
            if hashlib.sha256(raw).hexdigest() != FIXTURES[path]:
                blocked.add(path)
            continue
        data = json.loads(raw)
        if operator_document(data):
            blocked.add(path)
    if blocked:
        for path in sorted(blocked):
            print(f"Remove private or ignored file from the index: {path!r}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
