package indicators

// These datasets have one published scope and no municipality column.
// The scope tag must agree with the portal. Occitanie is a region. The
// railway figures cover each operator's network, not individual cities.
func fixedSeries() []aggregateSeries {
	chapter := aggregateSeries{
		id: "budget_revenue_by_chapter", label: "City budget revenue by chapter and operation type",
		city: "barcelona", title: "revenues evolution by chapter of the budget of barcelona",
		value: "imports milions eur", unit: "million EUR",
		keys:       []string{"any", "codi capitol", "codi tipologia operacions", "imports milions eur"},
		dimensions: map[string]string{"any": "year", "codi capitol": "chapter", "codi tipologia operacions": "operation"},
		extras:     []string{"nom capitol", "tipologia operacions"},
	}
	spending := chapter
	spending.id = "budget_spending_by_chapter"
	spending.label = "City budget expenditure by chapter and operation type"
	spending.title = "expenditures evolution of the budget of barcelona city council"
	return []aggregateSeries{
		chapter, spending,
		{
			id: "fgc_carbon_footprint", label: "FGC carbon footprint by emissions scope and source",
			city: "fgc", title: "petjada de carboni historic dades agregades",
			value: "total", unit: "tCO2e",
			keys:       []string{"any", "abast", "distribucio de les emissions de geh per fonts d emissio", "unitat", "total"},
			dimensions: map[string]string{"any": "year", "abast": "emissions_scope", "distribucio de les emissions de geh per fonts d emissio": "emissions_source", "unitat": "unit"},
			extras:     []string{"descripcio abast"},
		},
		{
			id: "current_spending_by_program", label: "Current city expenditure by budget program",
			city: "barcelona", title: "evolution of the current expenditures by policy of the budget of barcelona city council",
			value: "import milions eur", unit: "million EUR",
			keys:       []string{"any", "codi programa", "import milions eur"},
			dimensions: map[string]string{"any": "year", "codi programa": "program"},
			extras:     []string{"nom programa"},
		},
		{
			id: "neighborhood_area", label: "Area by neighbourhood",
			city: "barcelona", title: "neighborhoods area size of the city of barcelona",
			value: "superficie ha", unit: "ha",
			keys:       []string{"any", "codi districte", "codi barri", "superficie ha"},
			dimensions: map[string]string{"any": "year", "codi districte": "district", "codi barri": "neighborhood"},
			extras:     []string{"nom barri", "nom districte"},
		},
		{
			id: "insured_spa_patients", label: "Socially insured patients by thermal spa",
			city: "occitanie", title: "frequentation des stations thermales en occitanie",
			value: "nombre de curistes assures sociaux", unit: "count",
			keys:       []string{"annee", "stations thermales", "nombre de curistes assures sociaux"},
			dimensions: map[string]string{"annee": "year", "stations thermales": "station"},
		},
		{
			id: "rail_security_staff", label: "SNCF railway security staff by sex",
			city: "sncf", title: "effectif des agents de la sûrete ferroviaire depuis 2011",
			value: "effectif", unit: "count", keys: []string{"annee", "sexe", "effectif"},
			dimensions: map[string]string{"annee": "year", "sexe": "sex"},
		},
	}
}

func fixedAliases() []struct{ id, phrases string } {
	return []struct{ id, phrases string }{
		{"budget_revenue_by_chapter", "budget revenue by chapter|budget revenues by chapter|ingressos pressupostaris per capitol|ingresos presupuestarios por capitulo|доходы бюджета по главам"},
		{"budget_spending_by_chapter", "budget spending by chapter|budget expenditure by chapter|despeses pressupostaries per capitol|gastos presupuestarios por capitulo|расходы бюджета по главам"},
		{"current_spending_by_program", "current spending by program|current expenditure by policy|despeses corrents per programa|gasto corriente por programa|текущие расходы по программам"},
		{"neighborhood_area", "area by neighborhood|area by neighbourhood|neighborhood area|neighbourhood area|superficie per barri|superficie por barrio|площадь по кварталам"},
		{"insured_spa_patients", "insured spa patients|insured thermal spa patients|curistes assures sociaux|pacients termals assegurats|pacientes termales asegurados|застрахованные пациенты термальных курортов"},
		{"fgc_carbon_footprint", "carbon footprint by scope and source|carbon footprint|petjada de carboni|huella de carbono|углеродный след"},
		{"rail_security_staff", "railway security staff|rail security staff|agents de la sûrete ferroviaire|personal de seguretat ferroviaria|personal de seguridad ferroviaria|сотрудники железнодорожной охраны"},
	}
}

// A scale printed on each record must agree with the reviewed scale even
// if two publishers use units in the same family. Reject missing units.
func fixedUnitsOK(id string, w sampleWindow) bool {
	if id != "fgc_carbon_footprint" {
		return true
	}
	for _, page := range w.Pages {
		for _, row := range page.Rows {
			label, ok := row["unitat"].(string)
			if !ok {
				return false
			}
			if status, _, _, _ := unitAlignment(label, "tCO2e"); status != "same" {
				return false
			}
		}
	}
	return true
}
