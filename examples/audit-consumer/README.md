# Verify two audit reports offline

A repeated wall hour can be valid. A missing row at the start of a window can go undetected by a spacing check. This example uses one synthetic stream and an explicit roster to show both cases. Python reads the two JSON reports directly and checks their contents against the source bytes. It imports no Civic packages.

## Run

Use Python 3.11+ with IANA zone data and the two operator commands from a [full build](../../docs/clients.md#build-and-test-the-project). Run at the checkout root.

```bash
out="$PWD/bin/0.57.0"
example=examples/audit-consumer
python3 -B "$example/consume.py" positive --bin "$out"
python3 -B "$example/consume.py" negative --bin "$out"
python3 -B "$example/test_consumer.py" "$out" -v
```

Both cases exit 0 and emit one JSON object. The negative case contains genuine diagnostic findings by construction. A changed byte, swapped report, mismatched contract or failed check exits nonzero with no JSON on stdout. The tests exercise both paths. No store, network or third-party Python packages are needed.

## Inputs and checks

[consume.py](consume.py) defines two CSV streams with two synthetic IDs. Each covers four hourly UTC slots in `[2024-10-26T23:00:00Z, 2024-10-27T03:00:00Z)`. The clock checker uses `Europe/Madrid`, a 3,600-second cadence and a 30-second delay limit. The coverage checker uses the same width and inclusive age limit. For this fixture alone, `value` is an explicit 0/1 service flag. The projection preserves UTC instants and empty device fields. It never converts the supplied civil label to assign a bin.

The reader checks SHA-256 over the original CSV, projected rows, roster and each complete stdout stream against [pins.json](pins.json) before parsing reports. The four report digests come from the audit commands at `214c7252cb5d6bf81eeffffce87f959cf67a9701`. The reader also checks both schema names, configurations, declared input hashes, row counts, bin edges and partitions. Python independently checks civil labels by round-tripping both folds and counts missing UTC slots within each ID's observed span. These cross-checks rely on the aligned, unique keys in the fixtures. General streams may contain duplicates, irregular intervals or several rows per bin.

| Finding | Positive | Negative |
| --- | ---: | ---: |
| Matched UTC and local pairs | 8 of 8 | 5 of 6 |
| Repeated-hour labels resolved by UTC | 4 of 4 | 3 of 4 |
| Interior missing hourly slots | 0 | 1 |
| Absent roster ID and bin combinations | 0 | 2 |
| Stale-only combinations | 0 | 1 |
| Uncertain combinations | 0 | 1 |

In the negative stream B is absent from the first bin. A is absent at 01:00 UTC between two observations. Only the latter is an interior gap. Local 02:00 occurs at both `+02:00` and `+01:00`. B's final 02:00 label matches neither occurrence at its supplied UTC instant. B still has a recent device reading in that bin. A's missing device time counts as uncertain.

## Read previously saved reports

For an independent replay, put the original CLI stdout bytes in `clock.json` and `coverage.json` in one private directory per case. With `dir` pointing to the negative pair, run the following command on a machine without Civic executables.

```bash
python3 -B examples/audit-consumer/consume.py negative --reports "$dir"
```

This mode accepts only the pinned synthetic reports, up to 64 KiB each. Preserve whitespace and final newlines. It derives the same three input byte streams locally. The returned `civic-audit-example/v1` summary is specific to this example. It includes the five digests, both configurations, offset-bearing bin labels, interior missing slots, counts and interpretation limits. Retain the original [clock](../../docs/clock-audit.md) and [coverage](../../docs/temporal-audit.md) reports separately for full evidence. Keep generated files out of Git.

A digest verifies content relative to trusted pins. The two diagnostics share observations. Neither establishes service status, trips, outages, reasons for a gap or the suitability of a threshold for another use.
