package indicators

import (
	"math/big"
	"strings"
)

// Arithmetic in operator mappings is more restrictive than unit discovery.
// In particular, logarithmic levels need an explicit aggregation method.
type unitUse int

const (
	describeOnly unitUse = iota
	meanOnly
	meanOrSum
)

// canonical value = input * scale + offset. Never mutate the registry's
// shared rational operands when applying a conversion.
type conversion struct {
	unit          string
	use           unitUse
	scale, offset *big.Rat
}

func (c conversion) allows(summary string) bool {
	return summary == "mean" && c.use >= meanOnly || summary == "sum" && c.use == meanOrSum
}

// Normalize typography only. Arbitrary case folding confuses MW with mW,
// and stripping punctuation loses exponents, quotients and percent signs.
var unitSymbols = strings.NewReplacer(
	"²", "2", "³", "3", "µ", "u", "μ", "u", "º", "°", "₂", "2",
	" / ", "/", " /", "/", "/ ", "/",
)

func unitKey(label string) string {
	return unitSymbols.Replace(strings.Join(strings.Fields(label), " "))
}

func lookupUnit(label string) (conversion, bool) {
	if !clean(label) {
		return conversion{}, false
	}
	u, ok := units[unitKey(label)]
	return u, ok
}

// unitAlignment returns the exact affine conversion from right to left.
// Sharing a dimension says nothing about the measurement method or scope.
func unitAlignment(left, right string) (status, canonical, scale, offset string) {
	l, ok := lookupUnit(left)
	r, ok2 := lookupUnit(right)
	if !ok || !ok2 {
		return "unknown", "", "", ""
	}
	if l.unit != r.unit {
		return "incompatible", "", "", ""
	}
	if l.scale.Cmp(r.scale) == 0 && l.offset.Cmp(r.offset) == 0 {
		return "same", l.unit, "1", "0"
	}
	k := new(big.Rat).Quo(r.scale, l.scale)
	b := new(big.Rat).Sub(r.offset, l.offset)
	b.Quo(b, l.scale)
	return "convertible", l.unit, k.RatString(), b.RatString()
}

// Each family has one canonical spelling. Conversion constants are exact
// fractions or decimal strings. Scales apply only inside a single family.
var units = func() map[string]conversion {
	index := make(map[string]conversion)
	decimal := func(value string) *big.Rat {
		n, ok := new(big.Rat).SetString(value)
		if !ok {
			panic("invalid conversion factor " + value)
		}
		return n
	}
	type variant struct{ scale, offset, labels string }
	scaled := func(scale, labels string) variant { return variant{scale, "0", labels} }
	add := func(unit string, use unitUse, aliases string, others ...variant) {
		for _, v := range append(others, scaled("1", unit+"|"+aliases)) {
			c := conversion{unit, use, decimal(v.scale), decimal(v.offset)}
			for _, name := range strings.Split(v.labels, "|") {
				if name == "" {
					continue
				}
				key := unitKey(name)
				if _, exists := index[key]; exists {
					panic("duplicate unit label " + name)
				}
				index[key] = c
			}
		}
	}

	add("degC", meanOnly, "°C|° C|Celsius|celsius|degrees Celsius|graus Celsius|grados Celsius|degrés Celsius",
		variant{"1", "-273.15", "K|kelvin|Kelvin"}, variant{"5/9", "-160/9", "degF|°F|° F|Fahrenheit|fahrenheit|degrees Fahrenheit"})
	add("fraction", meanOnly, "ratio|proportion|proporció|proporción",
		scaled("0.01", "%|percent|percentage|percentatge|porcentaje|pourcentage"),
		scaled("0.001", "‰|per mille|per mil|por mil"))
	add("percentage point", meanOnly, "percentage points|punts percentuals|puntos porcentuales|points de pourcentage")
	add("count", meanOrSum, "counts|recompte|recuento")
	add("person", meanOrSum, "persons|people|persones|personas|personnes|residents|habitants|habitantes",
		scaled("1000", "thousand persons|thousand people|milers de persones|miles de personas|milers d'habitants"),
		scaled("1000000", "million persons|million people|milions de persones|millones de personas"))
	add("household", meanOrSum, "households|llars|hogares|ménages")
	add("s", meanOrSum, "sec|second|seconds|segons|segundos|secondes",
		scaled("0.001", "ms|milliseconds"), scaled("60", "min|minute|minutes|minuts|minutos"),
		scaled("3600", "h|hour|hours|hores|horas|heures"))
	// Calendar days and business days cannot be silently reduced to hours.
	add("day", meanOrSum, "days|dia|dies|día|días|jours")
	add("mm", meanOrSum, "millimetres|millimeters|mil·límetres|milímetros|millimètres",
		scaled("10", "cm|centimetres|centimeters|centímetres|centímetros"),
		scaled("1000", "m|metres|meters|metros|mètres"),
		scaled("1000000", "km|kilometres|kilometers|quilòmetres|kilómetros|kilomètres"))
	add("m2", meanOrSum, "square metres|square meters|metres quadrats|metros cuadrados|mètres carrés",
		scaled("10000", "ha|hectares|hectàrees|hectáreas"), scaled("1000000", "km2|square kilometres|square kilometers"))
	add("m3", meanOrSum, "cubic metres|cubic meters|metres cúbics|metros cúbicos|mètres cubes",
		scaled("0.001", "L|l|litres|liters|litros"), scaled("1000", "dam3"), scaled("1000000", "hm3"), scaled("1000000000", "km3"))
	add("kg", meanOrSum, "kilograms|quilograms|kilogramos|kilogrammes",
		scaled("0.001", "g|grams|gramos|grammes"), scaled("0.000001", "mg"), scaled("1000", "t|tonnes|tones|toneladas"))
	add("kgCO2", meanOrSum, "kg CO2", scaled("1000", "tCO2|t CO2"))
	add("kgCO2e", meanOrSum, "kg CO2e|kgCO2eq", scaled("1000", "tCO2e|t CO2e|tCO2eq"))
	add("Pa", meanOnly, "pascal|pascals", scaled("100", "hPa|mbar"), scaled("1000", "kPa"), scaled("100000", "bar"))
	add("ug/m3", meanOnly, "", scaled("0.001", "ng/m3"), scaled("1000", "mg/m3|ug/L|ug/l"), scaled("1000000", "g/m3|mg/L|mg/l"))
	add("ppm", meanOnly, "", scaled("0.001", "ppb"))
	add("W", meanOnly, "watt|watts", scaled("1000", "kW"), scaled("1000000", "MW"), scaled("1000000000", "GW"))
	add("Wh", meanOrSum, "", scaled("1000", "kWh"), scaled("1000000", "MWh"), scaled("1000000000", "GWh"), scaled("1000000000000", "TWh"))
	add("kWh/person", meanOnly, "kWh/hab|kWh/habitant|kWh/habitante", scaled("1000", "MWh/person"))

	// Keep rates and their denominators explicit. A mean speed can be
	// converted, but summing rates or integrating over assumed hours cannot.
	add("m/s", meanOnly, "", scaled("5/18", "km/h|kmh"))
	add("mm/h", meanOnly, "mm/hour|mm/hora", scaled("60", "mm/min"))
	add("mm/day", meanOnly, "mm/dia|mm/día")
	add("m3/s", meanOnly, "", scaled("0.001", "L/s|l/s"), scaled("1/3600", "m3/h"))
	add("m3/day", meanOnly, "m3/dia|m3/día", scaled("0.001", "L/day|l/day"))
	add("person/km2", meanOnly, "persons/km2|hab/km2|habitants/km2|habitantes/km2", scaled("100", "person/ha|persons/ha|hab/ha"))
	add("kg/ha", meanOnly, "", scaled("1000", "t/ha"))
	add("kg/person", meanOnly, "kg/hab|kg/habitant|kg/habitante")
	add("kg/person/day", meanOnly, "kg/hab/dia|kg/hab/día|kg/hab/day")
	add("kg/person/year", meanOnly, "kg/hab/any|kg/hab/año|kg/hab/year")

	add("EUR", meanOrSum, "€|euro|euros|eur",
		scaled("1000", "thousand EUR|thousand euros|milers €|milers d'euros|miles de euros|milliers d'euros"),
		scaled("1000000", "million EUR|million euros|milions €|milions d'euros|millones de euros|millions d'euros"))
	add("USD", meanOrSum, "")
	add("GBP", meanOrSum, "")
	add("EUR/person", meanOnly, "€/person|€/hab|€/habitant|€/habitante|EUR/hab|euros per habitant|euros por habitante",
		scaled("1000", "thousand EUR/person"))
	add("EUR/household", meanOnly, "€/household|€/llar|€/hogar")
	add("EUR/m2", meanOnly, "€/m2")
	add("EUR/kWh", meanOnly, "€/kWh", scaled("0.001", "EUR/MWh|€/MWh"))

	add("trip", meanOrSum, "trips|viatges|viajes")
	add("vehicle", meanOrSum, "vehicles|vehículos")
	add("passenger", meanOrSum, "passengers|passatgers|pasajeros|voyageurs")
	add("trip-km", meanOrSum, "")
	add("t-km", meanOrSum, "tonne-km|tonnes-km|toneladas-km")
	add("passenger-km", meanOrSum, "viajeros-km|voyageurs-km")
	add("train-km", meanOrSum, "tren-km")
	add("vehicle-km", meanOrSum, "")
	add("seat-km", meanOrSum, "")
	add("dB", describeOnly, "")
	add("dB(A)", describeOnly, "dBA")
	add("degree", describeOnly, "degrees|°")
	add("GT", describeOnly, "gross tonnage")
	return index
}()
