# Civic Data MCP 0.57.0 review

Local candidate for owner review. No release or tag has been created. The [CI badge](../README.md) describes the default branch. The candidate needs its own successful CI run on the exact reviewed commit before publication.

## Changes

- Since 0.56.0 the full build includes [civic-clock-audit](clock-audit.md). It checks UTC and civil timestamp pairs, repeated or nonexistent local times, duplicates, conflicts, gaps and device delay. The [roster audit](temporal-audit.md) remains a separate offline command.
- Since 0.57.0-rc.1 the build identifies itself as `0.57.0`. The [offline example](../examples/audit-consumer/README.md) verifies both reports against the same synthetic observations with a Python reader. CI now runs the consumer and checks for unreviewed output in the Git index.
- Both `civic-clock-audit/v1` and `civic-temporal-audit/v1` keep their exact bytes for the pinned inputs. The example summary has its own format. There are no changes to MCP tools, the three tool schemas, dependencies or stored data. Neither audit exposes a file reader over MCP.
- The version change affects build fingerprints and the `producer_version` of newly exported [handoff receipts](research-handoff.md). Preserve earlier receipts, manifest bytes and trusted digests. Review executable hashes before creating a new [module lock](modules.md#pin-an-installation).

## Verify a fresh candidate

Start at the root of the exact candidate tree. Use an empty destination. The current [CI workflow](../.github/workflows/ci.yml) uses Linux, Go 1.26.x, Python 3.14 with DuckDB 2.0.1, jq and libarchive-tools. For offline use, populate the Go module cache beforehand and make IANA zone data available to Python. The public file check reads the Git index. Run it on the complete intended file set.

```bash
set -euo pipefail
export GOTOOLCHAIN=local GOWORK=off GOPROXY=off
python3 -B scripts/check_public.py
go mod verify
go mod tidy -diff
go vet ./...
out="$PWD/bin/0.57.0"
bash scripts/build_local.sh "$out"
"$out/civic" version | jq -e '.version == "0.57.0"'
"$out/civic-data-mcp" -version | jq -e '.version == "0.57.0"'
bash scripts/check_clock_audits.sh "$out"
python3 -B examples/audit-consumer/test_consumer.py "$out" -v
"$out/universal/civic" schemas | jq -e --slurpfile checked schemas/universal-v1.json '$checked == [.]'
"$out/civic" schemas | jq -e --slurpfile checked schemas/v1.json '$checked == [.]'
"$out/civic" -online schemas | jq -e --slurpfile checked schemas/online-v1.json '$checked == [.]'
CIVIC_BIN="$out" CIVIC_UNIVERSAL_BIN="$out/universal" go test -count=1 ./...
python3 -B -m unittest discover -s scripts -v
```

Review skipped tests and their prerequisites. Compare the three original report fixtures byte for byte and verify the four additional reports against the [example digests](../examples/audit-consumer/pins.json). A valid negative example should report one interior gap and two absent roster entries. Stop on any unexpected difference and investigate the first divergent input or output. Keep generated reports and build directories private.

## Rollback

Keep the previous binary directory, provider set, pack configuration, lock and client settings together. Verify the saved candidate before switching back.

```bash
previous="$PWD/bin/0.57.0-rc.1"
"$previous/civic" version | jq -e '.version == "0.57.0-rc.1"'
bash scripts/check_clock_audits.sh "$previous"
python3 -B examples/audit-consumer/test_consumer.py "$previous" -v
```

Restore the previous client paths and matching lock, restart the client and confirm the expected tools with [doctor](clients.md#try-the-full-server). No store rollback is needed. A return to 0.56.0 also removes the clock command. Keep the prior audit receipts as recorded.
