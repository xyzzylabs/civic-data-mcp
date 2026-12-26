# Check the roster denominator offline

Run the executable with an absolute path to a trusted [temporal audit](../../docs/temporal-audit.md) binary. The check uses Python 3.11+ and its standard library. The synthetic CSV inputs are already in the source tree. No store or network is needed.

```bash
cli="$PWD/bin/0.57.0/civic-temporal-audit"
examples/roster-control/check.py "$cli"
python3 -B examples/roster-control/test_control.py "$cli" -v
```

With only the source tree and Go installed, build the command in a fresh directory first.

```bash
work=$(mktemp -d)
cli="$work/civic-temporal-audit"
GOWORK=off GOPROXY=off GOTOOLCHAIN=local CGO_ENABLED=0 \
  go build -mod=readonly -buildvcs=false -trimpath -o "$cli" ./cmd/civic-temporal-audit
examples/roster-control/check.py "$cli"
```

## Expected result

A successful check writes one [JSON object](schema.json) with `schema` set to `civic-roster-control/v1` and `missing_roster_refused` set to `true`. Each case includes the SHA-256 of the corresponding CLI stdout bytes in `report_sha256`. A failure exits nonzero without a summary. The SHA-256 of the complete successful summary, including its final LF, is `a4cd277fc886fc2f4bd170f992b9cdedc316d172ba199d51383fb906b65a228f`.

| Case | rows_read | roster_size | id_bins | listed | no_row | stale_only | uncertain | recent | recent_in_service |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `baseline` | 15 | 8 | 24 | 8 | 16 | 1 | 4 | 3 | 1 |
| `duplicate_row` | 16 | 8 | 24 | 8 | 16 | 1 | 4 | 3 | 1 |
| `without_a` | 15 | 7 | 21 | 8 | 13 | 1 | 4 | 3 | 1 |

The window is `[10000, 12700)` in Unix seconds with three 900-second bins. Each roster member contributes once per bin, including the empty final bin. `roster_size` counts distinct IDs in the supplied roster. `id_bins` counts all opportunities to observe those IDs. `listed` counts ID-bin pairs with one or more matching snapshots. The baseline has seven listed IDs in the first bin, one in the second and zero in the third. The sum happens to equal the roster size.

- In every bin, `listed + no_row = roster_size` and `listed = recent + stale_only + uncertain`. The four uncertainty reasons partition `uncertain`.
- `recent` requires at least one device age from 0 through 900 seconds inclusive. `recent_in_service` additionally requires a positive flag on a qualifying row. C's flagged row is 901 seconds old. Its 900-second row is unflagged. Only B qualifies for both checks in the first bin.
- Across the baseline window, 3 of 24 roster opportunities have recent evidence and 3 of 8 listed opportunities have recent evidence. The different denominators answer different questions. Neither establishes service availability, trips or outages.

The checker independently groups the pinned rows by ID and snapshot interval, verifies all fields and compares the baseline report byte for byte. It appends a copy of B's first row and checks that every bin stays identical. It also removes A from a temporary roster. Both A rows are outside the window, including one exactly at the exclusive end. This removes one absence in each bin while preserving the listed counts. A missing roster file must produce exit 1 and empty stdout. All changes are temporary.

## Exact fixture bytes

| File | SHA-256 |
| --- | --- |
| [roster.txt](../../cmd/civic-temporal-audit/testdata/roster.txt) | `b9abcdfcb8c2838ce6c15693a1c6743c3194a8e19f650b0eb310c8a6ca299bd2` |
| [rows.txt](../../cmd/civic-temporal-audit/testdata/rows.txt) | `598f4a718e57fdfcaf94e8eed9264d580bff0ab810e10198b3367fd32cd7ca95` |
| [expected.json](../../cmd/civic-temporal-audit/testdata/expected.json) | `4084163e2c82b007ae3e87f598fa050f3ae4d0e8fd9a5ccb598f092411dd9549` |
