# Isolated measurement windows

For a paired, sandboxed reader and client, see the [P2 workflow](research-p2.md). This page describes the standalone reader. A trusted operator chooses the exact interval, prepares a separate data directory and starts a different executable. The client cannot request a different mode, store or interval. The executable contains no catalogue, source readers, weather, event feed, receipt service, calendar or scorer. The accompanying operator files can identify times and locations. Keep them separate.

## Prepare a limited release

Run in the project directory with a built [Research Edition](research-p1.md). Supply the approved first elapsed-hour ordinal and number of hours. This example uses a synthetic choice of interval to demonstrate mechanics. It defines no study split.

```sh
umask 077
base=.local/research-2024-2025
id=$(jq -er .dataset_sha256 "$base/query.json")
work=$(mktemp -d)
head -c 32 /dev/urandom > "$work/run.key"
bin/civic-isolate -store "$base/store" -dataset-sha256 "$id" \
  -from 10 -hours 48 -key "$work/run.key" -out "$work/run"
run=$work/run
pin=$(jq -er .view_sha256 "$run/receipt.json")
```

The operator verifies the P0 release, checks the clock, cell order, typed measurements and mask vocabulary, then rewrites both identifiers using an independent key. Each run starts at relative hour zero. No original token, date, place name, source ID, URL, absolute coordinates or key is copied to the view. Relative coordinates in metres preserve the source grid orientation and distances. Every cell, including empty ones, remains present. Only hours in the selected half-open interval are exported.

- `view/index.json` contains a numeric relative grid, opaque area and time keys, local weekday (Monday 1), hour, repeated-hour flag and digests of the sanitized data blocks. Retain its SHA-256 separately. The reader checks the directory inventory and verifies each requested block before decoding. The operator verifies every block before release.
- `mapping.json` is private. It links new tokens to P0 area IDs, centres, P0 hour IDs and the UTC clock. `receipt.json` records the view and mapping digests. Both are outside the reader directory.
- The P1 package includes a full two-year test view at `.local/research-p1-2024-2025/operator/view`. This exposes all elapsed hours to its reader. Prepare a smaller view for any time-restricted exercise. A key change rotates identifiers but cannot hide repeated numeric patterns.

## Read the view

Launch the service under the operator's control. Give the client only its stdio connection. On the tested macOS host the wrapper clears the environment, applies a default-deny profile with system loader support and permits reading the view. It fails if the OS cannot apply the profile. Do not nest macOS profiles. A different host needs its own equivalent filesystem, process and network isolation.

```sh
scripts/research_window_macos.sh bin/civic-window "$run/view" "$pin"
```

Supply a final tool name to use the same code as a CLI. The two read-only MCP tools expose identical objects. All arguments are required. Pages contain 1–96 entries. Pass the next offset or start returned by the reader. A last partial page has no continuation.

```sh
area=$(echo '{"offset":0,"limit":1}' |
  scripts/research_window_macos.sh bin/civic-window "$run/view" "$pin" list_areas |
  jq -er '.cells[0].area_id')
jq -n --arg id "$area" '{area_id:$id,start:0,limit:2}' |
  scripts/research_window_macos.sh bin/civic-window "$run/view" "$pin" read_window
```

Each result carries a relative position in time, an opaque hour key and two measures. `noise_db` is a median of usable instrument summaries. `bike_fraction_change` is a median absolute change in stock fraction. Both expose reporting, fresh, usable and known-active counts, a nullable eligibility denominator, an explicit unknown reason and exclusion flags. A numerical zero and a null measurement have distinct encodings. See the [underlying measurement definitions](research.md#measurement-rules).

## Trusted relinking and checks

Only an evaluator outside the reader can look up tokens. For a real experiment withhold the mapping until outputs are fixed. The following operator check relinks a mechanical sample. Verify the detached receipt through the private inventory first.

```sh
want=$(jq -er .mapping_sha256 "$run/receipt.json")
printf '%s  %s\n' "$want" "$run/mapping.json" | shasum -a 256 -c -
hour=$(jq -er '.hours[0].hour_id' "$run/view/index.json")
jq --arg a "$area" --arg h "$hour" '{area:.areas[$a],hour:.hours[$h]}' "$run/mapping.json"
```

`TestIsolateMappingCanaries` checks private markers, clean and changed keys, a window crossing a month boundary, reattachment, symlinks, tampering and out-of-scope queries. `TestIsolatedReader` exercises a real MCP client, CLI parity, tool listings, errors, prompts, resources and trace output. Run with an absolute `CIVIC_WINDOW_RUN` and `CIVIC_BIN`. Optionally set `CIVIC_WINDOW_LAUNCH` to the absolute wrapper path. The probe checks the local profile with disposable fixtures. It does not contact a remote host.

```sh
go test ./internal/research -run Isolate
CIVIC_BIN="$PWD/bin" CIVIC_WINDOW_RUN="$run" \
  CIVIC_WINDOW_LAUNCH="$PWD/scripts/research_window_macos.sh" \
  go test -count=1 ./integration -run '^TestIsolatedReader$'
mkdir "$work/fixture"
printf fixture > "$work/fixture/allowed"
printf private > "$work/withheld"
CGO_ENABLED=0 go build -trimpath -o "$work/probe" integration/testdata/window_probe.go
scripts/research_window_macos.sh "$work/probe" "$work/fixture" "$work/withheld"
```

The wrapper confines the reader process only. The client, other tools, launch arguments, host logs and any notebook or file access need independent controls. Grid shape, weekly patterns, DST and missingness can reveal the city or clock. This interface cannot certify blindness. Do not expose the ordinary service, evaluator store, project directory, key, report or live network to a restricted client.
