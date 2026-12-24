# Freeze operator-selected measurement partitions

The operator assigns each month of a [P0 export](research.md) to one role and binds the plan to its [P1 report](research-p1.md). This is an engineering check, not a study design. Do not commit the assignment, the inventory or the [window selection](research-p2.md).

## Synthetic plan

This example illustrates the file format only. The digests are placeholders. Use the actual export and report digests and assign all 1-24 consecutive local civil months exactly once. Valid roles are `development`, `withheld`, `history` and `candidate`. Only development windows can be locked for a rehearsal.

```json
{
  "schema": "research-partitions/v1",
  "dataset_sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "quality_sha256": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
  "months": [
    {"month": "2001-01", "role": "history"},
    {"month": "2001-02", "role": "development"}
  ]
}
```

## Create and verify offline

Set `CIVIC_RESEARCH_STORE`, `CIVIC_QUALITY_STORE` and `CIVIC_PARTITIONS` to absolute private paths. Run from the checkout root. For a first freeze, retain the receipt digest independently after checking the assigned months. Changing the roles, input pins or even plan formatting changes that digest.

```sh
set -eu
umask 077
work=$(mktemp -d)
go build -trimpath -o "$work/civic-freeze" ./cmd/civic-freeze
"$work/civic-freeze" -store "$CIVIC_RESEARCH_STORE" -quality-store "$CIVIC_QUALITY_STORE" \
  -plan "$CIVIC_PARTITIONS" -out "$work/freeze"
jq '.roles' "$work/freeze/freeze.json"
```

For verification, export the independently retained `CIVIC_FREEZE_SHA256` and the three paths above. Use the original private directory or a fresh reproduction in the following commands.

```sh
"$work/civic-freeze" -store "$CIVIC_RESEARCH_STORE" -quality-store "$CIVIC_QUALITY_STORE" \
  -plan "$CIVIC_PARTITIONS" -verify "$work/freeze" -freeze-sha256 "$CIVIC_FREEZE_SHA256"
go test -count=1 -race ./cmd/civic-freeze
```

The command verifies all monthly P0 measurement, spatial link and private mapping files, checks the entire pinned P1 quality report and reconciles monthly support. It writes `freeze.json` followed by `receipt.json` in a new private directory. Verification repeats the computation and requires exact bytes, the detached digest and exactly these two regular files. Keep the input snapshots immutable during the operation. Testing original publication bytes and reconstructing the P1 tables are separate [replay checks](research-p1.md#offline-replay).

## Reading the manifest

- `from` is a zero-based elapsed hour ordinal relative to the complete P0 export. The half-open range is `[from, from + hours)`. The clock follows Europe/Madrid month boundaries and preserves both occurrences of a repeated hour. Use individual month bounds. Never concatenate the role totals into a continuous time range.
- `cell_hours` includes every square in every hour. `empty_cell_hours` counts rows with neither channel reporting nearby. `both_usable_cell_hours` requires usable primary features within 500 m of the same centre. `both_usable_hours` counts elapsed hours with both primary networks usable somewhere in the city, potentially in different locations.
- `noise_gap_hours` and `bicing_gap_hours` count citywide absences of reports. The corresponding interval arrays use exact UTC bounds. CityBikes counts refer only to gaps. XEMA strict and checked totals overlap. The checked tier includes retrospective daily consistency. All ten district rows are retained, including zero support.
- This is a private inventory. It discloses original times, geography, roles and source digests. It never writes a reader view or supplies access to a client. Keep it outside the [isolated reader](research-window.md). A role string alone cannot restrict file or tool access.
