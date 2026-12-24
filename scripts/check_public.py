"""Check the Git index, including force-added files, before publishing."""
import json
import os
import subprocess
import sys


OPERATOR_SCHEMAS = {
    "research-partitions/v1", "research-freeze/v1", "research-quality/v1",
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
    return (data.get("schema") in OPERATOR_SCHEMAS
            or {"view_sha256", "mapping_sha256"} <= data.keys()
            or {"view_sha256", "dataset_sha256", "areas", "hours"} <= data.keys()
            or {"schema", "index_id", "engine_version", "months", "cell_hours"} <= data.keys())


def main():
    if subprocess.check_output(["git", "rev-parse", "--show-prefix"]).strip():
        sys.exit("Run this check from the checkout root.")
    blocked = set(paths("--ignored", "--exclude-per-directory=.gitignore"))
    for path in paths():
        if path in blocked or not path.lower().endswith(".json"):
            continue
        # Inspect the staged object even if the working copy was edited later.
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
