# Research Edition P2: paired measurement transfer

This macOS workflow checks whether MCP stdio and a direct JSON control deliver the same measurements to an isolated client. A separate [operator check](research-reconcile.md) compares them with the original panel. It runs no detector, model, scoring workflow or calendar lookup.

## Choose a private window

First [freeze an explicit monthly plan](research-partitions.md). Keep both the plan and the window list outside the checkout or under `.local/`. The public repository supplies neither a study split nor a default set of dates.

This synthetic window uses the second month of the example plan. Replace the placeholder digest with the independently retained freeze pin. Each offset counts elapsed hours from the start of its month, including clock changes. Use 1-24 non-overlapping windows, each inside a development month and no larger than two million cell-hours.

```json
{
  "schema": "measurement-rehearsal/v1",
  "freeze_sha256": "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
  "windows": [{"name": "sample", "month": "2001-02", "offset": 0, "hours": 24}]
}
```

Use absolute paths to the private P0, P1 and P2 directories, the partition plan and the window list. The operator provides one private key per window in `$P2/keys`. Run from the checkout root with matching binaries, Python 3.9+, jq and shasum. The host must allow macOS sandbox profiles. There is no unrestricted fallback.

```sh
set -eu
umask 077
work=$(mktemp -d)
bin/civic-pair check
python3 -B scripts/research_trial.py lock --bin bin --store "$P0/store" \
  --quality "$P1/report" --freeze "$P2/freeze" --keys "$P2/keys" \
  --partitions "$CIVIC_PARTITIONS" --windows "$CIVIC_WINDOWS" --out "$work/locked"
```

## Replay a completed rehearsal

For a completed package with `freeze`, `keys`, `locked`, `result` and `verification` directories, supply an independently retained verification digest. The replay script rebuilds the freeze and lock, runs both transports and reconciles each receipt. It refuses an occupied destination or changed inputs. SHA-256 checks establish content identity, not who produced the data.

```sh
scripts/research_p2_replay.sh bin "$P0" "$P1" "$P2" "$work/replay" \
  "$EXPECTED_VERIFICATION_SHA256" "$CIVIC_PARTITIONS" "$CIVIC_WINDOWS"
```

The operator script and binaries are themselves pinned. Replay older packages from their matching private source snapshots using the invocation recorded there. Do not replace their pins to match a new build. For a fresh build with the module cache already populated:

```sh
export GOFLAGS=-buildvcs=false GOPROXY=off GOWORK=off GOTOOLCHAIN=local
mkdir -p "$work/bin"
go build -trimpath -o "$work/bin/" ./cmd/civic-freeze ./cmd/civic-isolate ./cmd/civic-reconcile
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$work/bin/" \
  ./cmd/civic-window ./cmd/civic-pair ./cmd/civic-rehearse
```

## Operator boundaries

1. **Prepare.** `civic-freeze` verifies the source packages. `scripts/research_trial.py lock` checks the detached freeze digest, rejects overlap and releases only bounded windows inside individual development months. It binds the script and executable hashes, relative ranges, private key digests and reader receipts. Each window requires its own independent 32-byte private key. Use fresh keys for unrelated releases.
2. **Transfer.** `run` accepts a pinned lock. The trusted supervisor reads the private plan. The [client](research-client.md) gets a transport selector, two anonymous protocol pipes and a separate output descriptor. The client cannot read the view files. The [reader](research-window.md) can read the selected view and serves only `list_areas` and `read_window`. Each transport starts new processes. The launcher exposes a single small receipt after equality and clean shutdown. Runtime diagnostics never become a measurement result.
3. **Reconcile.** `verify` first pins the completed result and every client artifact. The separate operator executable independently traverses the release before opening the private crosswalk. It then verifies the original P0 panel. Input and output directories are separate. The published local verification includes original UTC bounds and belongs only to the operator.

The local inputs under `locked/` include private receipts and mappings. The replay script copies only the operator lock, window specification and view directories into a temporary runner tree. Neither the lock nor this whole tree belongs in the client. A run's relative order is visible throughout the selected slice. For a strict as-of cutoff, release a slice that ends exactly at the cutoff. There is no incremental forecasting policy in this exercise.

## Isolation checks and limits

The default-deny profiles permit the executable, required system files and macOS loader bootstrap. The reader alone also receives its view. Before each pair a diagnostic verifies that both profiles deny reads of private markers, writes, helper execution and a loopback listener. A separate synthetic integration test checks the actual pair against marker disclosure, a changed index pin, an extra file and altered block bytes. Run these tests from the checkout.

```sh
python3 -B -m unittest -v scripts.test_research_trial
go test -race -count=1 ./cmd/civic-freeze ./cmd/civic-rehearse ./cmd/civic-reconcile \
  ./cmd/civic-window ./internal/research ./internal/window
CIVIC_BIN="$PWD/bin" CIVIC_PAIR_ISOLATION=1 go test -count=1 ./integration -run '^TestSandboxPair$'
```

This check covers the supplied program and host. It cannot certify a third-party desktop agent, a model provider, independent tools or another operating system. The grid outline, missingness, local hour and clock changes can permit recognition. Operating-system time and computational side channels are outside the guarantee. The ordinary MCP service, project checkout and maps must stay out of any restricted agent session. No study approval, release of a candidate test set or scientific conclusion follows from the rehearsal.
