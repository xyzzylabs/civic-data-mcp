# Reconcile a completed measurement rehearsal

Run `civic-reconcile` only in the trusted operator environment, after the client exits and the exact summary bytes have been fixed. The command accepts no predictions, labels or calendar. It reads no remote sources and never changes the input store. Keep the receipt and UTC bounds out of the client environment.

## Inputs and checks

Use a [verified partition assignment](research-partitions.md) and an [isolated release](research-window.md). The release consists of an operator directory containing `receipt.json`, `mapping.json` and `view/`. The client summary is the single JSON line from the completed rehearsal, including its terminating newline. The operator must retain the expected release digest independently and pin the summary before any private relinking.

1. Check both file digests, exact JSON fields and counts. Require one contiguous interval of at most two million cell-hours, covering every grid cell.
2. Open the isolated view with its pinned digest and verify all compressed blocks. Traverse every area and its hours in order. Independently recompute the client counts, boundary tokens and measurement digest from the typed JSON stream. The stream contains one cell followed by all its rows, each encoded with Go `json.Encoder.Encode`.
3. Only after this comparison succeeds, open the pinned private mapping and verify the original P0 export. Check the one-to-one identifier links, all grid centres and the relative coordinates. Reconstruct the expected UTC and local clock from elapsed hours in Europe/Madrid, including repeated hours.
4. Scan the source panel and private clock for every intersecting month. Compare every released pair of channel records with its exact source cell-hour. This covers reporting, freshness, usability, known activity, eligibility, missing-denominator reasons, numerical values and exclusion masks. Sort flags for comparison. Preserve the difference between a blank measurement and a valid zero. The order conversion stores one 32-byte comparison digest per row.
5. Emit a single `civic-reconciliation/v1` operator receipt on success. Its `until_utc` bound is exclusive. A mismatch fails without emitting a successful receipt.

## Offline command

Set `RUN` to the operator release directory and `SUMMARY` to the completed summary file. Use `RECEIPT_SHA256` and `SUMMARY_SHA256` from the operator's detached run record, plus the previously approved `FROM` and `HOURS`. The first elapsed hour in the source dataset has ordinal zero.

```sh
go build -trimpath -o bin/civic-reconcile ./cmd/civic-reconcile
base=.local/research-2024-2025
id=cbd3c7721b8b472e87cbf0d65c075846f047bf36a1e950bfc0198c705a776eb2
bin/civic-reconcile -store "$base/store" -dataset-sha256 "$id" \
  -run "$RUN" -receipt-sha256 "$RECEIPT_SHA256" \
  -summary "$SUMMARY" -summary-sha256 "$SUMMARY_SHA256" \
  -from "$FROM" -hours "$HOURS"
go test -race -count=1 ./cmd/civic-reconcile
```

The synthetic fixture crosses an autumn clock change and a month boundary. It exercises changed summaries, missing or duplicate fields, shifted intervals, altered private geometry, invalid pins, symlinks and measurement flags.

This check establishes agreement with the pinned panel for the requested interval. It does not choose an eligible study split, authenticate the publisher, certify blindness, or establish that a detector is accurate.
