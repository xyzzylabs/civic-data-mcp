package indicators

import (
	"math/big"
	"testing"
)

func TestUnitAlignment(t *testing.T) {
	for _, tc := range []struct{ left, right, status, canonical, scale, offset string }{
		{"degC", "°F", "convertible", "degC", "5/9", "-160/9"},
		{"Fahrenheit", "grados Celsius", "convertible", "degC", "9/5", "32"},
		{"K", "° C", "convertible", "degC", "1", "5463/20"},
		{"m/s", "km/h", "convertible", "m/s", "5/18", "0"},
		{"km²", "hectàrees", "convertible", "m2", "1/100", "0"},
		{"mg/m3", "μg / m³", "convertible", "ug/m3", "1/1000", "0"},
		{"µg/m³", "ug/m3", "same", "ug/m3", "1", "0"},
		{"mg/L", "g/m³", "same", "ug/m3", "1", "0"},
		{"GWh", "MWh", "convertible", "Wh", "1/1000", "0"},
		{"€/kWh", "EUR/MWh", "convertible", "EUR/kWh", "1/1000", "0"},
		{"person", "milers de persones", "convertible", "person", "1000", "0"},
		{"milions €", "euros", "convertible", "EUR", "1/1000000", "0"},
		{"%", "fraction", "convertible", "fraction", "100", "0"},
		{"%", "‰", "convertible", "fraction", "1/10", "0"},
		{"kgCO₂", "tCO2", "convertible", "kgCO2", "1000", "0"},
		{"person/km²", "person/ha", "convertible", "person/km2", "100", "0"},
		{"m³/s", "m3/h", "convertible", "m3/s", "1/3600", "0"},
		{"dB(A)", "dBA", "same", "dB(A)", "1", "0"},
	} {
		status, canonical, scale, offset := unitAlignment(tc.left, tc.right)
		if status != tc.status || canonical != tc.canonical || scale != tc.scale || offset != tc.offset {
			t.Errorf("%+v => %s %s %s %s", tc, status, canonical, scale, offset)
		}
	}
	for _, tc := range [][2]string{{"count", "person"}, {"person", "passenger"}, {"mg/m³", "ppm"}, {"kgCO2", "kgCO2e"}, {"%", "percentage points"}, {"mm", "mm/h"}, {"h", "day"}, {"kg/person/year", "kg/person/day"}, {"MWh", "MW"}, {"passenger-km", "train-km"}, {"EUR", "EUR/person"}, {"EUR", "USD"}, {"dB", "dBA"}} {
		if status, canonical, scale, offset := unitAlignment(tc[0], tc[1]); status != "incompatible" || canonical != "" || scale != "" || offset != "" {
			t.Errorf("incompatible units %v => %s %s %s %s", tc, status, canonical, scale, offset)
		}
	}
	for _, label := range []string{"", "mwh", "mWh", "mW", "MG", "Mg", "$", "C", "kWh/month", "€ per month", "index", "kW\nh", "m 2", "unknown"} {
		if status, _, _, _ := unitAlignment(label, label); status != "unknown" {
			t.Errorf("%q => %s", label, status)
		}
	}
}

func TestUnitRegistry(t *testing.T) {
	families := map[string]bool{}
	for label, c := range units {
		families[c.unit] = true
		canonical, ok := lookupUnit(c.unit)
		if !ok || canonical.use != c.use || canonical.scale.Cmp(big.NewRat(1, 1)) != 0 || canonical.offset.Sign() != 0 || c.scale.Sign() <= 0 {
			t.Fatal("broken unit family", label, c.unit)
		}
		if c.use == describeOnly {
			continue
		}
		_, _, factor, offset := unitAlignment(c.unit, label)
		if factor != c.scale.RatString() || offset != c.offset.RatString() {
			t.Fatal(label, factor, offset)
		}
	}
	t.Logf("%d canonical units, %d normalized labels", len(families), len(units))
}

func TestUnitMappingPaths(t *testing.T) {
	root := t.TempDir()
	a := setupTable(t, root, "left", "area,year,duration\n01,2019,36\n01,2020,18\n01,2021,0\n", "km/h")
	b := setupTable(t, root, "right", "area,year,duration\n01,2019,10\n01,2020,5\n01,2021,0\n", "m/s")
	for _, m := range []*mapping{&a, &b} {
		m.Indicator, m.Label = "speed", "Mean speed"
	}
	v, err := verifyPair(t, root, a, b)
	if err != nil || v.Status != "equivalent_projection" || v.Equal != 3 {
		t.Fatal(v, err)
	}
	b = setupTable(t, root, "right", "area,year,duration\n02,2019,10\n02,2020,5\n02,2021,0\n", "m/s")
	b.Indicator, b.Label = "speed", "Mean speed"
	save(t, root, a, b)
	r := registered(t)
	got := r.call(t, root, "compare_territories", `{"indicator":"speed","baseline":{"source_key":"left","territory":"01"},"comparison":{"source_key":"right","territory":"02"}}`).(Comparison)
	if got.Status != "completed" || len(got.Rows) != 1 || got.Rows[0].Unit != "m/s" || got.Rows[0].Baseline != 5 || got.Rows[0].Difference != 0 {
		t.Fatal(got)
	}
	for _, unit := range []string{"km/h", "mm/h", "%", "ug/m3", "dB(A)", "kW", "person/km2", "EUR/MWh", "K", "day business"} {
		a.Summary, a.Unit = "sum", unit
		save(t, root, a)
		if _, err := tableEntries(root); err == nil {
			t.Errorf("accepted sum of %s", unit)
		}
	}
	for _, unit := range []string{"dB", "dB(A)", "degree", "GT", "mwh"} {
		a.Summary, a.Unit = "mean", unit
		save(t, root, a)
		if _, err := tableEntries(root); err == nil {
			t.Errorf("accepted mean of %s", unit)
		}
	}
}
