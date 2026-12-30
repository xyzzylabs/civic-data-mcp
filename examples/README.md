# Examples

Run the linked guides from the repository root. Keep downloaded data and generated stores in a private directory outside these examples.

## Shared engine

- [Verify clock and coverage reports offline](audit-consumer/README.md) using the same synthetic stream across a daylight saving transition.
- The [local pack fixture](packs/) demonstrates [importing a table without Go](../docs/packs.md#add-a-local-table-without-go).
- [Portal queries](portal-join/) demonstrate [capture and offline joins](../docs/portal-joins.md) using Barcelona data. The capture script accesses public portals.
- [Address, street and district requests](bulk-join/) accompany the [polygon join guide](../docs/bulk-joins.md).

## Resource checks

- [Compare catalogues and trace annual counts](../docs/resources.md) through the shared CLI and MCP tools.
- [Inspect a prefix](payload-kind/README.md), [record inventory links](resource-inventory/README.md) and [compare request identities](request-identity/README.md).
- [Project counts](annual-counts/README.md), [read notes](annual-notes/README.md), [locate records](annual-locators/README.md) and [assemble a long panel](annual-panel/README.md). The [shared reader](../internal/annualtable/README.md) preserves the separate contracts.

## Regional catalogues

- For Catalonia, see the [Vic join](vic-join.json) in the [municipal guide](../docs/catalonia.md) and the [city coverage script](power-coverage.sh) and [regional grid example](power-region/) in the [POWER guide](../docs/power.md).
- The [XEMA points](xema-points.json) and [Barcelona counter directory](counter-directory.json) are examples of [source packs](../docs/packs.md).
- The [April 2024 mobility guide](../docs/mobility.md) links the [MITMS flows](flows/), [traffic](traffic/) and [gauge](gauges/) inputs to their respective checks.

## Research Edition

The [Barcelona plans](research/) accompany the [panel build](../docs/research.md) and [P1 checks](../docs/research-p1.md). See the [operator scripts](../scripts/README.md) for replay.
