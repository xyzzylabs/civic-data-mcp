#!/usr/bin/env python3
"""Convert a stream of screened synthetic binary observations to paired masks."""

import json
import re
import sys


def unique_object(pairs):
    obj = dict(pairs)
    if len(obj) != len(pairs):
        raise ValueError
    return obj


def convert(line):
    case = json.loads(line.decode("utf-8"), object_pairs_hook=unique_object)
    if not isinstance(case, dict) or case.keys() != {"id", "roster", "rows"}:
        raise ValueError
    name, roster, rows = case["id"], case["roster"], case["rows"]
    if not isinstance(name, str) or not re.fullmatch(r"[a-z][a-z0-9_]{0,31}", name):
        raise ValueError
    if not isinstance(roster, str) or not re.fullmatch(r"[A-H]{1,8}", roster):
        raise ValueError
    if roster != "".join(sorted(set(roster))) or not isinstance(rows, list) or len(rows) > 64:
        raise ValueError

    masks = [dict.fromkeys(roster, "?") for _ in range(2)]
    for row in rows:
        if not isinstance(row, list) or len(row) != 3:
            raise ValueError
        member, period, value = row
        if not isinstance(member, str) or member not in masks[0]:
            raise ValueError
        # JSON booleans compare equal to integers in Python.
        if any(type(x) is not int or x not in (0, 1) for x in (period, value)):
            raise ValueError
        if masks[period][member] not in ("?", str(value)):
            raise ValueError
        masks[period][member] = str(value)

    return {"schema": "paired_mask/v1", "id": name, "roster": roster,
            "before": "".join(masks[0].values()), "after": "".join(masks[1].values())}


def main():
    if len(sys.argv) != 1:
        return 1
    try:
        for line in sys.stdin.buffer:
            result = json.dumps(convert(line), separators=(",", ":"))
            sys.stdout.buffer.write(result.encode("ascii") + b"\n")
            sys.stdout.buffer.flush()
    except (ValueError, RecursionError, OSError):
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
