# Unit matching and conversion

[Dataset audits](semantics.md) compare published units for each shared measurement. [Reviewed mappings](indicators.md) use the same registry when reading numerical values. A unit match alone cannot establish that two sources measure the same population, period or quantity.

## Interpret an alignment

| Status | Meaning |
|---|---|
| `same` | Both labels have the same scale and offset within one family. |
| `convertible` | The units share a family and have a known conversion. |
| `incompatible` | Both labels are recognized in separate families. |
| `unknown` | A label is missing or unsupported. Even two identical unknown labels need review. |
| `ambiguous` | Multiple candidate fields prevent an unambiguous selection. |
| `adapter_normalized` | A documented adapter transforms a source quantity, such as a rate over a known interval. |

For `same` and `convertible`, use `left_value = right_value × right_to_left_scale + right_to_left_offset`. Both coefficients are exact rational strings. The `canonical` unit is the common target for numerical comparisons. This can differ from either source unit. Reviewed projection checks keep exact decimal and rational values through the equality test. Statistical summaries use floating point after conversion.

## Choose a unit for a reviewed mapping

Within each group the first unit is canonical. Separate groups never convert automatically. The [registry](../internal/indicators/units.go) lists additional language variants and accepted spellings. Symbols are case sensitive. Unicode micro signs and superscript exponents are supported.

| Quantities | Groups | Summaries |
|---|---|---|
| People and records | `person, thousand persons, million persons` · `household` · `count` | mean or sum |
| Duration and length | `s, ms, min, h` · `day` · `mm, cm, m, km` | mean or sum |
| Area and volume | `m2, ha, km2` · `m3, L, dam3, hm3, km3` | mean or sum |
| Mass and emissions | `kg, mg, g, t` · `kgCO2, tCO2` · `kgCO2e, tCO2e` | mean or sum |
| Energy | `Wh, kWh, MWh, GWh, TWh` | mean or sum |
| Money | `EUR, thousand EUR, million EUR` · `USD` · `GBP` | mean or sum |
| Mobility | `trip` · `passenger` · `vehicle` · `trip-km` · `passenger-km` · `train-km` · `seat-km` · `vehicle-km` · `t-km` | mean or sum |
| Temperature and pressure | `degC, K, degF` · `Pa, hPa, mbar, kPa, bar` | mean |
| Shares and changes | `fraction, %, ‰` · `percentage point` | mean |
| Concentrations | `ug/m3, ng/m3, mg/m3, g/m3, ug/L, mg/L` · `ppm, ppb` | mean |
| Speed and flow | `m/s, km/h` · `mm/h, mm/min` · `mm/day` · `m3/s, L/s, m3/h` · `m3/day, L/day` | mean |
| Power and usage | `W, kW, MW, GW` · `kWh/person, MWh/person` | mean |
| Density and per-person mass | `person/km2, person/ha` · `kg/ha, t/ha` · `kg/person` · `kg/person/day` · `kg/person/year` | mean |
| Prices and per-capita figures | `EUR/kWh, EUR/MWh` · `EUR/person, thousand EUR/person` · `EUR/household` · `EUR/m2` | mean |
| Sound, angular coordinates and gross tonnage | `dB` · `dB(A)` · `degree` · `GT` | descriptive only |

Only choose a sum when the underlying observations are additive over the selected periods. A population stock, a cumulative budget or a repeated area may require another summary. Check the denominator and weighting before using a mean. No exchange rate, assumed hours per day, calendar length, atmospheric conditions or logarithmic sound aggregation are supplied by this registry.
