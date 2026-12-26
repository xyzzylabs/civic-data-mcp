package indicators

// Reus reports initial appropriations and revenue estimates in euros. Keep
// each budget line at its published granularity. WiFi counts connections,
// not unique users. The CNMC scope is Spain across the listed technologies.
func extraSeries() []aggregateSeries {
	return []aggregateSeries{
		{
			id: "reus_initial_revenue", label: "Initial municipal budget revenue estimates by organisation and economic code",
			city: "reus", title: "pressupost inicial de previsio d ingressos de l ajuntament de reus",
			value: "previsions ingressos inicials", unit: "EUR",
			keys:       []string{"any", "organica", "economica", "previsions ingressos inicials"},
			dimensions: map[string]string{"any": "year", "organica": "org", "economica": "economic"},
			extras:     []string{"descripcio partida"},
		},
		{
			id: "reus_initial_expenditure", label: "Initial municipal budget appropriations by organisation, program and economic code",
			city: "reus", title: "pressupost inicial de despesa de l ajuntament de reus",
			value: "credits inicials", unit: "EUR",
			keys:       []string{"any", "organica", "programa", "economica", "credits inicials"},
			dimensions: map[string]string{"any": "year", "organica": "org", "programa": "program", "economica": "economic"},
			extras:     []string{"descripcio partida"},
		},
		{
			id: "reus_wifi_connections", label: "Public WiFi connections by antenna location and month",
			city: "reus", title: "connexions i usuaris xarxa publica reus wifi",
			value: "connexions", unit: "count",
			keys:       []string{"any", "mes", "ubicacio", "connexions"},
			dimensions: map[string]string{"any": "year", "mes": "month", "ubicacio": "station"},
			extras:     []string{"tiquets"},
		},
		{
			id: "cnmc_installations", label: "Electricity installations in Spain by technology for renewables, cogeneration and waste",
			city: "cnmc", title: "evolucion anual de la produccion de energia electrica a partir de fuentes de energia renovables cogeneracion y residuos en espana",
			value: "n instalaciones", unit: "count",
			keys:       []string{"anno", "tecnologia", "n instalaciones"},
			dimensions: map[string]string{"anno": "year", "tecnologia": "technology"},
			extras:     []string{"energia vendida", "potencia instalada"},
		},
	}
}

func extraAliases() []struct{ id, phrases string } {
	return []struct{ id, phrases string }{
		{"reus_initial_revenue", "initial budget revenue estimates|initial budget revenue|initial municipal budget revenue|pressupost inicial de previsio d ingressos|ingressos pressupostaris inicials|ingresos presupuestarios iniciales|первоначальные доходы бюджета"},
		{"reus_initial_expenditure", "initial budget expenditure|initial budget spending|initial municipal budget expenditure|pressupost inicial de despesa|despeses pressupostaries inicials|gastos presupuestarios iniciales|первоначальные расходы бюджета"},
		{"reus_wifi_connections", "public wifi connections|public wi fi connections|connexions wifi publiques|connexions a la xarxa wifi publica|conexiones wifi publicas|подключения к общественному wifi"},
		{"cnmc_installations", "electricity installations by technology|instal lacions electriques per tecnologia|instalaciones electricas por tecnologia|число электроустановок по технологиям"},
	}
}
