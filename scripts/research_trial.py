#!/usr/bin/env python3
"""Lock, rehearse and independently reconcile development measurement windows."""
import argparse
import contextlib
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile

TOOLS = ("civic-freeze", "civic-isolate", "civic-window", "civic-pair", "civic-rehearse", "civic-reconcile")
CONTROL = ("mcp", "direct")
NAME = re.compile(r"[a-z][a-z0-9_-]{0,31}")


def check(ok, reason):
    if not ok:
        raise ValueError(reason)


def digest(data):
    return hashlib.sha256(data).hexdigest()


def unique(pairs):
    result = dict(pairs)
    check(len(result) == len(pairs), "duplicate JSON key")
    return result


def decode(raw):
    return json.loads(raw, object_pairs_hook=unique)


def read(path, pin=None, limit=4 << 20):
    check(not path.is_symlink() and path.is_file() and 0 < path.stat().st_size <= limit,
          f"missing or invalid {path.name}")
    raw = path.read_bytes()
    check(len(raw) <= limit and (pin is None or digest(raw) == pin), f"pin mismatch for {path.name}")
    return raw


def encode(obj):
    return (json.dumps(obj, sort_keys=True, indent=2, allow_nan=False) + "\n").encode()


def save(path, raw):
    with path.open("xb") as f:
        f.write(raw)
        f.flush()
        os.fsync(f.fileno())
    path.chmod(0o400)
    return digest(raw)


@contextlib.contextmanager
def publish(out):
    check(not out.exists() and not out.is_symlink(), "destination must be new")
    with tempfile.TemporaryDirectory(dir=out.parent) as tmp:
        work = Path(tmp) / "staging"
        work.mkdir(mode=0o700)
        yield work
        check(not out.exists() and not out.is_symlink(), "destination no longer free")
        work.rename(out)


def builds(folder):
    pins = {k: digest(read(folder/k, limit=64 << 20)) for k in TOOLS}
    pins["operator.py"] = digest(read(Path(__file__)))
    return pins


def execute(binary, *args):
    proc = subprocess.run([binary, *map(str, args)], check=True, timeout=800, stdin=subprocess.DEVNULL,
                          stdout=subprocess.PIPE, stderr=subprocess.PIPE, env={"PATH": "/usr/bin:/bin"})
    check(not proc.stderr and len(proc.stdout) <= 8192, "unexpected tool diagnostics")
    return proc.stdout


def select(plan, frozen):
    check(set(plan) == {"schema", "freeze_sha256", "windows"} and
          plan["schema"] == "measurement-rehearsal/v1" and
          frozen["schema"] == "research-freeze/v1" and frozen["usage"] == "operator_rehearsal_only",
          "wrong rehearsal contract")
    check(1 <= len(plan["windows"]) <= 24, "invalid window count")
    months = {m["month"]: m for m in frozen["months"]}
    seen, periods = set(), []
    for row in plan["windows"]:
        check(set(row) == {"name", "month", "offset", "hours"} and
              NAME.fullmatch(row["name"]) and row["name"] not in seen, "window name or fields")
        name, start, hours = row["name"], row["offset"], row["hours"]
        seen.add(name)
        month = months.get(row["month"])
        check(month and month["role"] == "development", "only development windows can be released")
        check(type(start) is int and type(hours) is int and start >= 0 and hours > 0 and
              start + hours <= month["hours"] and hours * frozen["cells"] <= 2_000_000,
              "window exceeds the selected month or client bound")
        first = month["from"] + start
        check(all(first >= x["from"] + x["hours"] or first + hours <= x["from"] for x in periods),
              "overlapping release windows")
        periods.append({**row, "from": first})
    return periods


def lock(a, out):
    raw = read(a.windows)
    plan = decode(raw)
    pin = plan["freeze_sha256"]
    check(isinstance(pin, str) and re.fullmatch("[0-9a-f]{64}", pin), "missing freeze pin")
    frozen = decode(read(a.freeze/"freeze.json", pin))
    periods = select(plan, frozen)
    files = builds(a.bin)
    status = execute(a.bin/"civic-freeze", "-store", a.store, "-quality-store", a.quality,
                     "-plan", a.partitions, "-verify", a.freeze, "-freeze-sha256", pin)
    check(decode(status) == {"freeze_sha256": pin}, "freeze verification failed")
    save(out/"windows.json", raw)
    keypins = set()
    for part in periods:
        name, first, hours = part["name"], part["from"], part["hours"]
        key = a.keys/(name + ".key")
        key_data = read(key, limit=32)
        check(len(key_data) == 32 and digest(key_data) not in keypins and key.stat().st_mode & 0o077 == 0,
              "use separate private 32-byte keys")
        keypins.add(digest(key_data))
        run = out/name
        receipt = decode(execute(a.bin/"civic-isolate", "-store", a.store, "-dataset-sha256",
                                 frozen["dataset_sha256"], "-key", key, "-out", run,
                                 "-from", first, "-hours", hours))
        private = read(run/"receipt.json")
        check(receipt == decode(private) and receipt["hours"] == hours and
              receipt["rows"] == hours*frozen["cells"] and receipt["areas"] == frozen["cells"],
              "unexpected release shape")
        read(run/"view"/"index.json", receipt["view_sha256"])
        read(run/"mapping.json", receipt["mapping_sha256"], 8 << 20)
        read(key, digest(key_data), 32)
        part.update(view_sha256=receipt["view_sha256"], receipt_sha256=digest(private),
                    rows=receipt["rows"], key_sha256=digest(key_data))
    check(builds(a.bin) == files, "tool changed during preparation")
    return "lock", dict(schema="measurement-lock/v1", freeze_sha256=pin, windows_sha256=digest(raw),
                        dataset_sha256=frozen["dataset_sha256"], tools=files, windows=periods)


def locked(a):
    doc = decode(read(a.locked/"lock.json", a.lock_sha256))
    check(doc["schema"] == "measurement-lock/v1" and builds(a.bin) == doc["tools"], "toolchain mismatch")
    spec = decode(read(a.locked/"windows.json", doc["windows_sha256"]))
    check(spec["freeze_sha256"] == doc["freeze_sha256"] and
          len(spec["windows"]) == len(doc["windows"]) > 0, "plan mismatch")
    for item, part in zip(spec["windows"], doc["windows"]):
        check(NAME.fullmatch(part["name"]) and all(part[k] == v for k, v in item.items()), "window mismatch")
        index = a.locked/part["name"]/"view"/"index.json"
        check(not index.parent.is_symlink() and not index.parent.parent.is_symlink(), "symlinked view")
        read(index, part["view_sha256"])
    return doc


def run(a, out):
    """No original clock, dataset or map is needed to run a locked pair."""
    doc = locked(a)
    results = []
    for part in doc["windows"]:
        name = part["name"]
        data = execute(a.bin/"civic-pair", a.locked/name/"view", part["view_sha256"])
        sample = decode(data)
        check(sample["schema"] == "civic-rehearsal/v1" and sample["hours"] == part["hours"] and
              sample["rows"] == part["rows"], "unexpected client response")
        results.append(dict(name=name, summary_sha256=save(out/(name+".json"), data),
                            measurements_sha256=sample["measurements_sha256"]))
    check(builds(a.bin) == doc["tools"], "tool changed during exercise")
    return "result", dict(schema="measurement-result/v1", lock_sha256=a.lock_sha256,
                          transports=CONTROL, paired=True, windows=results)


def verify(a, out):
    """Only this stage reattaches a completed result to the private source."""
    doc = locked(a)
    result = decode(read(a.result/"result.json", a.result_sha256))
    check(result["schema"] == "measurement-result/v1" and result["lock_sha256"] == a.lock_sha256 and
          result["transports"] == list(CONTROL) and result["paired"] is True and
          len(result["windows"]) == len(doc["windows"]), "wrong result or input lock")
    # Pin every completed client artifact before opening any crosswalk.
    for p, r in zip(doc["windows"], result["windows"]):
        check(r["name"] == p["name"], "window order mismatch")
        read(a.result/(p["name"]+".json"), r["summary_sha256"], 4096)
    checks = []
    for p, r in zip(doc["windows"], result["windows"]):
        name = p["name"]
        proof = decode(execute(a.bin/"civic-reconcile", "-store", a.store,
                               "-dataset-sha256", doc["dataset_sha256"], "-run", a.locked/name,
                               "-receipt-sha256", p["receipt_sha256"], "-summary", a.result/(name+".json"),
                               "-summary-sha256", r["summary_sha256"], "-from", p["from"], "-hours", p["hours"]))
        check(proof["status"] == "verified" and proof["rows"] == p["rows"] and
              proof["view_sha256"] == p["view_sha256"] and
              proof["measurements_sha256"] == r["measurements_sha256"], "reconciliation failed")
        checks.append(dict(name=name, **proof))
    check(builds(a.bin) == doc["tools"], "tool changed during verification")
    return "verification", dict(schema="measurement-verification/v1", result_sha256=a.result_sha256,
                                lock_sha256=a.lock_sha256, status="verified", windows=checks,
                                rows=sum(p["rows"] for p in checks),
                                both_usable=sum(p["both_usable"] for p in checks))


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="action", required=True)
    for action in ("lock", "run", "verify"):
        command = sub.add_parser(action)
        command.add_argument("--bin", required=True, type=Path)
        command.add_argument("--out", required=True, type=Path)
        if action != "run":
            command.add_argument("--store", required=True, type=Path)
        if action == "lock":
            for arg in ("quality", "freeze", "keys", "partitions", "windows"):
                command.add_argument("--"+arg, required=True, type=Path)
        else:
            command.add_argument("--locked", required=True, type=Path)
            command.add_argument("--lock-sha256", required=True)
        if action == "verify":
            command.add_argument("--result", required=True, type=Path)
            command.add_argument("--result-sha256", required=True)
    args = parser.parse_args()
    with publish(args.out) as folder:
        name, receipt = {"lock": lock, "run": run, "verify": verify}[args.action](args, folder)
        pin = save(folder/(name+".json"), encode(receipt))
    print(pin)


if __name__ == "__main__":
    main()
