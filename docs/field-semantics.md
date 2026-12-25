# Interpreting field annotations

The [field classifier](../internal/indicators/field_semantics.go) and [measurement vocabulary](../internal/indicators/vocabulary.go) describe saved column names and declared types. They preserve the original spelling in `field`. A shared concept ID helps find related sources. A numerical comparison requires separate [indicator definitions](indicators.md), verified inputs and compatible periods.

| Evidence | What it establishes |
|---|---|
| `field_name` | A recognized name or declared column type suggests a role. Transport boardings and alightings have separate IDs. Numeric station identifiers remain identifiers. |
| `explicit_unit` | A recognized quantity and compatible unit appear together, a supported unit label identifies the quantity directly, or an explicit count names the counted entity. The original scale stays intact. |
| `unclassified` | The available metadata leaves the role unclear. This includes bare `longitud`, which can refer to length or longitude. |
| `adapter` in JSON-stat captures | The reader knows which columns carry dimensions, units, labels, statuses and cell values. |

The classifier understands selected Catalan, Spanish, English and French labels. It does not infer a unit from the city, portal, numeric type, sample range or nearby columns. Percentage and absolute changes, euros and millions of euros, and passenger-kilometres and train-kilometres have different meanings. A column named `value` alone supplies no indicator.

## Matching headings across publishers

Use the measurement ID to search [the semantic catalog](semantics.md). Review every raw heading if the same ID occurs more than once in a source. The [unit registry](../internal/indicators/units.go) compares recognized units and preserves unknowns. A matching unit says nothing about the choice of denominator population or reporting boundary.

| Domain | Evidence in a field heading | Interpretation |
|---|---|---|
| Administration | `dies_resposta` | `response_time` in days. Calendar and business-day rules still need verification. |
| Population | `NRE_DONES` and `% DONES` | A person count and a percentage carry separate IDs. |
| Education | `Matrícules. Total` and `matr_cules_total` | Both suggest `enrolments_total`. They cannot establish a count of unique students. |
| Finance | `PIB per habitant (milers EUR)` | `gdp_per_capita` in thousands of euros per resident. Price basis and territorial vintage remain unknown. |
| Waste | `kg_hab_any` and `Kg/hab/any recollida selectiva` | The same annual mass unit applies. The second explicitly limits the scope to separate collection. |
| Environment | `LAeq_d`, `LAeq_n` and `LAeq_den` | Different acoustic periods retain distinct IDs. Bare headings supply no decibel unit or clock. |
| Transport | `plazas_km_ofertadas` and `viajeros_km` | Offered seat distance and passenger distance have different units and IDs. |

The dictionary matches complete names. It keeps minima, maxima and means distinct, as well as requested and awarded amounts, tax treatments and household versus individual denominators. A bare `PES` can describe a survey weight. `Ingressos` can refer to income or admissions. Ambiguous forms remain unclassified unless supported by a more specific heading. The classifier preserves case-sensitive scale distinctions such as `MW` versus `mW` and `mg` versus `Mg`.

## Idescat captures

The [JSON-stat reader](../internal/indicators/cube_semantics.go) retains each dimension code and the publisher's label. A single `statistical_cell` field can span many categories. Check status and the category-specific unit for each cell. Decimal precision alone cannot establish a unit.

A column-wide unit hint is limited to complete, unprojected selections with one metric unit descriptor. Every category in the selection must have the same recognized label suffix and only precision metadata. A missing label, partial page or mixture of units leaves the unit unknown. This hint applies only to the selection. A comparison across sources still requires a reviewed definition.

## Local checks

With the corresponding [portal expansion](catalog-expansion.md) and [Idescat](idescat.md) audits available, run the focused tests from the repository root. Set each directory to the parent of its `store` directory.

```sh
CIVIC_EXPANSION_AUDIT="$expansion" CIVIC_IDESCAT_AUDIT="$idescat" \
  go test -count=1 -v -run '^Test(SemanticField|CubeSemantic)' ./internal/indicators
```
