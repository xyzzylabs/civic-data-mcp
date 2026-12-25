package indicators

import "testing"

func TestSemanticFieldVocabulary(t *testing.T) {
	for _, x := range []struct{ field, id, unit string }{
		{"DIES_RESPOSTA", "response_time", "day"},
		{"Délai de réponse (minutes)", "response_time", "min"},
		{"Temps de resposta (hores)", "response_time", "h"},
		{"Tiempo de respuesta (segundos)", "response_time", "s"},
		{"PIB (millions EUR)", "gdp", "million EUR"},
		{"PIB per habitant (milers EUR)", "gdp_per_capita", "thousand EUR/person"},
		{"Renta media por persona (€)", "mean_income_per_person", "EUR/person"},
		{"Renda neta mitjana per llar (€)", "mean_net_income_per_household", "EUR/household"},
		{"Preu (€/m²)", "price_per_area", "EUR/m2"},
		{"Pressupost / hab", "budget_per_resident", ""},
		{"Import_Adjudicació_amb_IVA", "awarded_including_vat", ""},
		{"Import adjudicat sense IVA (€)", "awarded_excluding_vat", "EUR"},
		{"Densitat (hab/ha)", "population_density", "person/ha"},
		{"Population density (persons per km²)", "population_density", "person/km2"},
		{"Matrícules. Dones", "enrolments_women", ""},
		{"matr_cules_total", "enrolments_total", ""},
		{"NRE_DONES", "women_count", "person"},
		{"Percentatge dones", "women_share", "%"},
		{"Taxa de natalitat (‰)", "birth_rate", "‰"},
		{"kg_hab_any_recollida_selectiva", "separate_collection_mass_per_resident_year", "kg/person/year"},
		{"Pression atmosphérique (hPa)", "atmospheric_pressure", "hPa"},
		{"Temperatura_mitjana (° C)", "mean_temperature", "degC"},
		{"precipitacio_acum", "accumulated_precipitation", ""},
		{"Cabal_riu_m3_s", "river_flow", "m3/s"},
		{"cabal_canal_m3_s", "canal_flow", "m3/s"},
		{"cabal_disseny_m3_dia", "design_flow", "m3/day"},
		{"o2_mg_l", "oxygen", "mg/L"},
		{"NO₂ (µg/m³)", "no2", "ug/m3"},
		{"NOX (mg/m³)", "nox", "mg/m3"},
		{"NO (ng/m³)", "no", "ng/m3"},
		{"H₂S (ppb)", "h2s", "ppb"},
		{"PM_2P5", "pm25", ""},
		{"PM 2,5 (μg/m³)", "pm25", "ug/m3"},
		{"LAeq_DEN", "laeq_den", ""},
		{"LAeq_N dB(A)", "laeq_night", "dB(A)"},
		{"Nivell_LAeq_1min", "laeq_1min", ""},
		{"train_empreinte_carbone_kgco2e", "rail_carbon_footprint", "kgCO2e"},
		{"Emissions_ Estalviades_KgCO2", "avoided_co2", "kgCO2"},
		{"PES_KG", "mass", "kg"},
		{"AUTOCONSUM_kWh", "self_consumption", "kWh"},
		{"NRE_VEHICLES", "vehicle_count", "vehicle"},
		{"t_km_neta", "net_freight_distance", "t-km"},
		{"plazas_km_ofertadas", "seat_distance", "seat-km"},
	} {
		got := fieldSemantic(x.field, "")
		if got.Field != x.field || got.ID != x.id || got.Unit != x.unit || got.Role != "measurement" || (got.Basis == "explicit_unit") != (x.unit != "") || got.Method != "" {
			t.Errorf("%s: expected %s %s, got %+v", x.field, x.id, x.unit, got)
		}
	}
}

func TestSemanticFieldConservativeEvidence(t *testing.T) {
	for _, name := range []string{
		"CO", "no", "co_mW", "NO₂ (Mg/m³)", "CO2 (µg*m3)", "pressure Mbar",
		"PES", "weight", "volum", "autoconsum", "vehicles", "assistents", "total homes",
		"kg / hab / any / cap", "total 75% i més", "població", "poblacion", "population 2024",
		"gdp per capita index", "PIB per habitant (index Catalunya=100)", "ingressos critic", "ingressos", "ingresos", "P16_M2",
		"variation million EUR", "change percentage", "energy_mWh", "income / count", "annual rainfall daily mm",
	} {
		if got := fieldSemantic(name, "numeric"); got.Role == "measurement" || got.Unit != "" {
			t.Errorf("unsupported measurement %s: %+v", name, got)
		}
	}
	for a, b := range map[string]string{
		"Kg/hab/any":                     "Kg/hab/any recollida selectiva",
		"total dones":                    "% dones",
		"NRE_HOMES":                      "NRE_DONES",
		"Vots totals":                    "Vots totals candidats",
		"PIB (millions EUR)":             "PIB per habitant (milers EUR)",
		"Renda neta mitjana per persona": "Renda bruta mitjana per persona",
		"Renda neta mitjana per llar":    "Renda neta mitjana per persona",
		"Import adjudicat euros":         "import sol·licitat euros",
		"Presupuesto euros":              "presupuesto por habitante euros",
		"temperature (degC)":             "minimum temperature (degC)",
		"LAeq_d":                         "LAeq_den", "LAeq_e": "LAeq_n", "LAeq_1min": "LAeq_1h",
		"flow rate m3/s":  "design flow m3/s",
		"seat-km offered": "passenger-km",
	} {
		x, y := fieldSemantic(a, ""), fieldSemantic(b, "")
		if x.Role != "measurement" || y.Role != "measurement" || x.ID == y.ID {
			t.Errorf("concepts not separated: %+v %+v", x, y)
		}
	}
}

func TestSemanticFieldTerritoryNames(t *testing.T) {
	for name, id := range map[string]string{
		"codi_municip_6": "municipality_code", "Codi municipi_5": "municipality_code", "codigo ine municipio": "municipality_code", "code_commune": "municipality_code",
		"codi comarca": "county_code", "codi provincia": "province_code", "municipi_nom": "municipality",
		"codi centre": "centre_code", "codi districte municipal": "district_code", "método": "method",
	} {
		got := fieldSemantic(name, "numeric")
		if got.ID != id || got.Unit != "" || got.Role == "measurement" {
			t.Errorf("identity %s: %+v", name, got)
		}
	}
	for _, s := range []string{"ine", "codi_ine", "mun"} {
		if fieldSemantic(s, "numeric").ID == "municipality_code" {
			t.Errorf("ambiguous %s assigned a municipality level", s)
		}
	}
}

func TestSemanticFieldUnitRegistry(t *testing.T) {
	ids, symbols := map[string]bool{}, map[string]bool{}
	for k, m := range fieldTerms {
		if m.Role != "measurement" {
			continue
		}
		ids[m.ID] = true
		if m.Unit == "" {
			continue
		}
		symbols[m.Unit] = true
		if _, ok := lookupUnit(m.Unit); !ok {
			t.Fatalf("unrecognized unit %q for %q", m.Unit, k)
		}
	}
	t.Logf("measurement IDs=%d unit labels=%d", len(ids), len(symbols))
}
