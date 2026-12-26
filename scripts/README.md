# Operator scripts

Run scripts from the repository root. The linked guides describe the required inputs. Keep private captures, stores and output directories separate from the [checked-in examples](../examples/README.md).

## Shared engine

- [Build the standalone CLI and MCP host](build_universal.sh) with zero or more [separate providers](../docs/modules.md).
- [Build both distributions](build_local.sh) and all 19 provider executables with separate JSON metadata in a new directory using cached Go dependencies. For a smaller build, pass selected names to `bash scripts/build_universal.sh bin/selected spatial weather`.
- [Convert a reviewed audit request](selection_from_audit.jq) into a [source selection](../docs/source-selection.md) request with an explicit scope.
- [Check the Git index](check_public.py) for ignored files and private operator documents before publishing.
- [Render a coverage report](coverage_viewer.py) from the [sample expansion guide](../docs/expanded-coverage.md) as a standalone offline explorer.

## Regional catalogues

- [Rebuild the Barcelona mobility inputs](check_mobility.py) from [April 2024](../docs/mobility.md). The [full-day check](check_mitms_day.py) uses the [MITMS archive](../docs/mitms-flows.md).
- [Check table capacity](check_scale.sh) on [eight archived TRAMS files](../docs/table-analytics.md#replay-the-capacity-check). The [scaling checks](check_scaling.sh) also need the first check's output and [two saved catalogues](../docs/scaling.md).

## Research Edition

Use the replay scripts with the corresponding private inputs and expected digests.

| Workflow | Guide | Script |
|---|---|---|
| Barcelona panel | [Build and verify](../docs/research.md) | [research_replay.sh](research_replay.sh) |
| Districts and quality | [P1](../docs/research-p1.md) | [research_p1_replay.sh](research_p1_replay.sh) |
| Measurement rehearsal | [P2](../docs/research-p2.md) | [research_p2_replay.sh](research_p2_replay.sh) |
