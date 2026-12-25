package indicators

import "strings"

// Quantity names identify a concept. Unit aliases are grouped by their
// original scale. Keep each complete heading intact, including denominators,
// aggregations, tax treatment and the population to which it refers.
type quantityTerms func(id, label, names string, units ...string)
type explicitTerms func(id, label, unit, names string)

func expandVocabulary(terms map[string]Measure, add func(role, id, label, names string), quantity quantityTerms) {
	// Some publishers put the unit first or encode it in the entire
	// heading. Register these spellings separately from optional suffixes.
	explicit := func(id, label, unit, names string) {
		for _, name := range strings.Split(names, "|") {
			terms[fieldKey(name)] = Measure{ID: id, Label: label, Unit: unit, Role: "measurement", Basis: "explicit_unit"}
		}
	}
	add("identifier", "municipality_code", "Municipality code", "ine5|ine6|codi de municipi|mun ine|codi municipi 5|codi municipi 5 digits|codi ine 5 txt|codi municipi ine|codi ine municipi|codigo ine municipio|codigo municipio ine|codi municipi idescat|codi idescat municipi|codi municipi 6|codi municip 6|codi municipi 6 digits|codi ine 6 txt|municipi codi|codimunicipi|codimun|codimuni|codi municipal|cdmun|codi municipi centre|code commune")
	add("identifier", "county_code", "County code", "codi comarca|codigo comarca|codcomarca|county code|codi comarca idescat|codi idescat comarca")
	add("identifier", "province_code", "Province code", "codi provincia|codigo provincia|codiprov|province code")
	add("identifier", "district_code", "District code", "codi districte municipal|codi districte mun")
	add("identifier", "postal_code", "Postal code", "codipostal|code postal")
	add("identifier", "street_code", "Street code", "codi carrer|codi via|codvia|street code")
	add("identifier", "centre_code", "Centre code", "codi centre|codigo centro|centre code")
	add("dimension", "municipality", "Municipality", "nommuni|nommunicipi|nom mun|nom muni|municipi nom|nom commune|municipality label|mun label")
	add("dimension", "country", "Country", "pais|pa s|country|pays")
	add("dimension", "province", "Province", "prov ncia|nomprovincia")
	add("dimension", "county", "County", "nomcomarca")
	add("dimension", "gender", "Gender", "genere|g nere|genero|gender")
	add("dimension", "unit", "Unit descriptor", "unitat mesura|unidad medida|unite|unite de mesure")
	add("dimension", "method", "Method descriptor", "method|methode|metode|metodo|metodologia|methodology")
	add("dimension", "parameter", "Parameter", "parameter|parametre|parametro")
	add("category", "air_pollutant", "Pollutant", "contaminant|contaminante|pollutant")
	add("time", "school_year", "School year", "curs escolar|any curs|curso escolar|school year|annee scolaire")
	add("time", "fiscal_year", "Fiscal year", "any exercici|any pressupost|fiscal year|ejercicio presupuestario")
	add("time", "year_month", "Year and month", "any mes|any i mes|ano mes|year month")
	add("time", "weekday", "Day of week", "dia setmana|dia de la setmana|dia semana|dia de la semana|day of week|weekday")
	add("time", "day_of_month", "Day of month", "dia mes|dia de mes|dia del mes|day of month")
	add("time", "time_band", "Time band", "tram horari|tramo horario|time band")
	add("time", "start_time", "Start time", "hora inici|hora inicio|start time")
	add("time", "end_time", "End time", "hora fi|hora final|hora fin|end time")
	add("time", "reading_date", "Reading date", "data lectura|fecha lectura|reading date")
	add("record", "station_name", "Station name", "nombre estacion|nom de la station")
	add("geometry", "geometry", "Spatial representation", "conjunt coordenades|geometria wgs84|geometria etrs89")
	add("geometry", "latitude", "Latitude", "latitud wgs84|latitude wgs84")
	add("geometry", "longitude", "Longitude", "longitud wgs84|longitude wgs84")

	populationTerms(quantity, explicit)
	financialTerms(quantity, explicit)
	mobilityTerms(quantity, explicit)
	environmentTerms(quantity, explicit)
}

func populationTerms(q quantityTerms, explicit explicitTerms) {
	explicit("population", "Population", "person", "num habitants|nombre habitants|nombre d habitants|numero de habitantes|number of inhabitants|population persons")
	explicit("population", "Population", "thousand persons", "population thousands|population thousand persons|population thousand people|poblacio milers de persones|poblacion miles de personas")
	explicit("population", "Population", "million persons", "population millions|population million persons|population million people|poblacio milions de persones|poblacion millones de personas")
	explicit("persons", "Person count", "person", "num persones|nombre persones|nombre de persones|quantitat persones|numero total persones|numero de personas|number of persons|number of people|person count")
	explicit("men_count", "Number of men", "person", "nre homes|num homes|nombre d homes|numero de hombres|number of men")
	explicit("women_count", "Number of women", "person", "nre dones|num dones|nombre de dones|total dones|dones total|numero de mujeres|number of women")
	explicit("men_share", "Share of men", "%", "percent homes|percentatge homes|percentatge d homes|porcentaje de hombres|men percent")
	explicit("women_share", "Share of women", "%", "percent dones|percentatge dones|percentatge de dones|porcentaje de mujeres|women percent")
	explicit("percentage", "Percentage with unspecified basis", "%", "percentatge|porcentaje|percentage|pourcentage")
	explicit("percentage_point_change", "Change in percentage points", "percentage point", "change percentage points|variacio punts percentuals|variacion puntos porcentuales")
	explicit("annual_change", "Annual change", "%", "variacio interanual percent|variacion interanual percent|year on year change percent")
	explicit("quarterly_change", "Quarterly change", "%", "variacio intertrimestral percent|variacion intertrimestral percent|quarterly change percent")
	q("population_density", "Population density", "densitat de poblacio|densidad de poblacion|population density|densite de population", "person/km2|persons per km2|hab/km2|inhabitants per km2", "person/ha|hab/ha")
	explicit("population_density", "Population density", "person/ha", "densitat hab/ha|densidad hab/ha")
	explicit("net_population_density", "Net population density", "person/ha", "densitat neta hab/ha|densidad neta hab/ha")
	q("dwellings", "Dwellings", "habitatges|nombre habitatges|numero de viviendas|dwellings")
	q("households", "Households", "households|llars|hogares")
	explicit("households", "Households", "household", "nombre de llars|nombre llars|numero de hogares|household count")
	q("enrolments_total", "Total enrolments", "matricules total|matr cules total|total matricules|total matriculas|total enrolments")
	q("enrolments_women", "Female enrolments", "matricules dones|matr cules dones|female enrolments")
	q("enrolments_men", "Male enrolments", "matricules homes|matr cules homes|male enrolments")
	q("students", "Students", "alumnes|nombre alumnes|numero de alumnos|student count")
	q("attendance", "Reported attendance", "total assistents|nombre assistents|attendance")
	q("participants", "Participants", "total participants|numero de participantes|participant count")
	q("reported_incidents", "Reported incidents", "incidents")
	explicit("reported_incidents", "Reported incidents", "count", "numero incidents gub|numero de incidentes|incident count")
	q("calls", "Calls", "trucades|nombre de trucades|numero de llamadas|call count")
	q("visits", "Visits", "n visites|nombre visites|numero de visitas|visit count")
	q("housing_capacity", "Total accommodation places", "total places allotjament|housing capacity")
	q("candidate_votes", "Votes for candidates", "vots totals candidats|votos a candidatos|candidate votes")
	q("birth_rate", "Birth rate", "taxa de natalitat|tasa de natalidad|birth rate|taux de natalite", "%|percent|pct", "‰|per mille|per mil|por mil")
	q("mortality_rate", "Mortality rate", "taxa de mortalitat|tasa de mortalidad|mortality rate|taux de mortalite", "%|percent|pct", "‰|per mille|per mil|por mil")
	q("voter_turnout", "Voter turnout", "participacio electoral|participacion electoral|voter turnout", "%|percent|pct", "fraction")
	q("socioeconomic_index", "Socioeconomic index", "index socioeconomic|indice socioeconomico|socioeconomic index")
}

func financialTerms(q quantityTerms, explicit explicitTerms) {
	const euros = "EUR|euros|euro|en euros"
	const thousands = "thousand EUR|milers eur|milers euros|miles de euros|thousand euros"
	const millions = "million EUR|milions eur|milions euros|millones de euros|millions eur|millions d euros|million euros"
	const perResident = "EUR/person|eur per person|euros habitant|eur hab|eur por habitante|eur|euros"
	explicit("amount", "Monetary amount", "million EUR", "import milions eur|import milions euros|importe millones de euros|amount million eur")
	explicit("amount", "Monetary amount", "thousand EUR", "import milers eur|import milers euros|importe miles de euros|amount thousand eur")
	q("total_amount", "Total amount", "import total|importe total|total amount", euros, thousands, millions)
	q("awarded_amount", "Awarded amount", "import adjudicat|import adjudicacio|importe de adjudicacion|awarded amount", euros)
	q("requested_amount", "Requested amount", "import sollicitat|import sol licitat|importe solicitado|requested amount", euros)
	q("awarded_including_vat", "Awarded amount including VAT", "import adjudicacio amb iva|import adjudicat amb iva|importe adjudicado con iva|awarded amount including vat", euros)
	q("awarded_excluding_vat", "Awarded amount excluding VAT", "import adjudicacio sense iva|import adjudicat sense iva|importe adjudicado sin iva|awarded amount excluding vat", euros)
	q("estimated_contract_value", "Estimated contract value", "valor estimat contracte|valor estimado del contrato|estimated contract value", euros)
	q("budget", "Budget", "pressupost|presupuesto|budget|pressupost de l entitat", euros, thousands, millions)
	q("budget_per_resident", "Budget per resident", "pressupost hab|pressupost per habitant|presupuesto por habitante|budget per resident", perResident)
	explicit("budget_execution_share", "Budget execution share", "%", "percent de realitzacio del pressupost|budget execution percent")
	q("debt", "Debt", "deute|deuda|debt|dette", euros, thousands, millions)
	q("outstanding_debt", "Outstanding debt", "deute viu|deuda viva|outstanding debt", euros)
	q("expenditure", "Expenditure", "despeses|gastos|expenditure|depenses", euros)
	q("expense_per_resident", "Expenditure per resident", "despeses hab|despeses per habitant|gastos por habitante|expenditure per resident", perResident)
	q("revenue_per_resident", "Revenue per resident", "ingressos hab|ingressos per habitant|ingresos por habitante|revenue per resident", perResident)
	q("investment", "Investment", "inversions|inversiones|investment", euros)
	q("investment_per_resident", "Investment per resident", "inversions hab|inversions per habitant|inversiones por habitante|investment per resident", perResident)
	q("cost", "Cost", "cost|coste|cout", euros)
	q("effective_cost", "Effective cost", "cost efectiu|coste efectivo|effective cost", euros)
	q("gdp", "Gross domestic product", "pib|gdp|producte interior brut|producto interior bruto|gross domestic product", euros, thousands, millions)
	q("gdp_per_capita", "GDP per resident", "pib per habitant|pib por habitante|gdp per capita", perResident)
	explicit("gdp_per_capita", "GDP per resident", "thousand EUR/person", "pib per habitant milers eur|pib por habitante miles de euros|gdp per capita thousand eur")
	q("gross_value_added", "Gross value added", "valor afegit brut|valor anadido bruto|gross value added", euros, thousands, millions)
	q("gross_income", "Gross income", "renda bruta|import renda bruta|renta bruta|gross income", euros)
	q("mean_income", "Mean income", "mitjana renda|renda mitjana|renta media|mean income", euros)
	q("median_income", "Median income", "mediana renda|mediana de la renda|renta mediana|median income", euros)
	q("mean_income_per_person", "Mean income per person", "renda mitjana per persona|renta media por persona|mean income per person", perResident)
	q("mean_gross_income_per_person", "Mean gross income per person", "renda bruta mitjana per persona|renta bruta media por persona|mean gross income per person", perResident)
	q("mean_net_income_per_person", "Mean net income per person", "renda neta mitjana per persona|renta neta media por persona|mean net income per person", perResident)
	q("mean_gross_income_per_household", "Mean gross household income", "renda bruta mitjana per llar|renta bruta mitjana per llar|renta bruta media por hogar|mean gross income per household", "EUR/household|eur|euros")
	q("mean_net_income_per_household", "Mean net household income", "renda neta mitjana per llar|renta neta media por hogar|mean net income per household", "EUR/household|eur|euros")
	q("price_per_area", "Price per square metre", "price per square metre|preu per metre quadrat|precio por metro cuadrado", "EUR/m2")
	explicit("price_per_area", "Price per square metre", "EUR/m2", "price eur/m2|preu eur/m2|precio eur/m2|prix eur/m2")
}

func mobilityTerms(q quantityTerms, explicit explicitTerms) {
	const seconds = "s|sec|seconds|segons|segundos|secondes"
	const minutes = "min|minutes|minuts|minutos"
	const hours = "h|hours|hores|horas|heures"
	const days = "day|days|dies|dias|jours"
	q("response_time", "Response time", "response time|temps resposta|temps de resposta|tiempo de respuesta|delai de reponse", seconds, minutes, hours, days)
	explicit("response_time", "Response time", "day", "dies resposta|dies de resposta|dias de respuesta|response days")
	q("contract_duration", "Contract duration", "durada contracte|durada del contracte|duracion del contrato|contract duration", days)
	q("current_travel_time", "Current travel time", "tempsactual|temps actual|tiempo actual de viaje|current travel time", seconds, minutes)
	q("mean_speed", "Mean speed", "velocitat mitjana|velocidad media|mean speed|vitesse moyenne", "km/h|kmh", "m/s")
	q("vehicle_count", "Vehicles", "vehicle count")
	explicit("vehicle_count", "Vehicles", "vehicle", "nombre vehicles|n vehicles|nre vehicles|nombre de vehicles|numero de vehiculos|number of vehicles")
	q("passengers", "Passengers", "passatgers|pasajeros|viajeros|passengers|voyageurs")
	explicit("passengers", "Passengers", "passenger", "number of passengers|numero de pasajeros|nombre de passatgers")
	q("trips", "Trips", "viatges|viajes|trips")
	explicit("trips", "Trips", "trip", "number of trips|numero de viajes|nombre de viatges")
	explicit("seat_distance", "Offered seat distance", "seat-km", "plazas km ofertadas|offered seat km|seat km offered")
	explicit("vehicle_distance", "Vehicle distance", "vehicle-km", "vehicle km|vehiculos km|vehicles km")
	explicit("net_freight_distance", "Net freight transport", "t-km", "t km neta|net tonne km")
	q("mechanical_bikes_available", "Mechanical bikes available", "num bikes available types mechanical|mechanical bikes available")
	q("electric_bikes_available", "Electric bikes available", "num bikes available types ebike|electric bikes available")
}

func environmentTerms(q quantityTerms, explicit explicitTerms) {
	const celsius = "degC|deg c|c|celsius"
	const fahrenheit = "degF|deg f|f|fahrenheit"
	const kelvin = "K|kelvin"
	q("mean_temperature", "Mean temperature", "temperatura mitjana|temperatura media|mean temperature|temperature moyenne", celsius, fahrenheit, kelvin)
	q("minimum_temperature", "Minimum temperature", "temperatura minima|minimum temperature|temperature minimale", celsius, fahrenheit, kelvin)
	q("maximum_temperature", "Maximum temperature", "temperatura maxima|maximum temperature|temperature maximale", celsius, fahrenheit, kelvin)
	q("mean_humidity", "Mean humidity", "humitat mitjana|humedad media|mean humidity", "%|percent|pct")
	q("relative_humidity", "Relative humidity", "r humidity|humidite relative", "%|percent|pct", "fraction")
	q("mean_wind_speed", "Mean wind speed", "velocitat vent mitj|velocitat mitjana del vent|velocidad media del viento|mean wind speed", "m/s", "km/h")
	q("maximum_wind_speed", "Maximum wind speed", "velocitat maxima del vent|velocidad maxima del viento|maximum wind speed", "m/s", "km/h")
	q("maximum_wind_gust", "Maximum wind gust", "ratxa vent max|ratxa maxima del vent|racha maxima de viento|maximum wind gust", "m/s", "km/h")
	q("pressure", "Pressure", "pressure|pressio|presion|pression", "Pa", "hPa", "kPa", "bar", "mbar")
	q("atmospheric_pressure", "Atmospheric pressure", "pressio atm|pressio atmosferica|presion atmosferica|atmospheric pressure|pression atmospherique", "Pa", "hPa", "kPa", "bar", "mbar")
	q("accumulated_precipitation", "Accumulated precipitation", "precipitacio acum|precipitacio acumulada|precipitacion acumulada|accumulated precipitation", "mm")
	q("maximum_precipitation", "Maximum precipitation", "precipitacio maxima|precipitacion maxima|maximum precipitation", "mm", "mm/h")
	q("laeq_1min", "One-minute equivalent sound level", "nivell laeq 1min|laeq 1min|laeq 1 min", "dB", "dB(A)|dba")
	q("laeq_hour", "Hourly equivalent sound level", "nivell laeq 1h|laeq 1h|hourly laeq", "dB", "dB(A)|dba")
	q("laeq_day", "Day sound level", "laeq d|laeq day", "dB", "dB(A)|dba")
	q("laeq_evening", "Evening sound level", "laeq e|laeq evening", "dB", "dB(A)|dba")
	q("laeq_night", "Night sound level", "laeq n|laeq night", "dB", "dB(A)|dba")
	q("laeq_den", "Day-evening-night sound level", "laeq den|laeq day evening night", "dB", "dB(A)|dba")
	q("mass", "Mass", "mass|massa|masa|masse|pes|peso|weight", "g", "kg", "t|tonnes|tones|toneladas")
	explicit("mass", "Mass", "kg", "kg|kilograms|quilograms|kilogramos")
	explicit("mass", "Mass", "t", "tonnes|toneladas")
	q("volume", "Volume", "volume|volum|volumen", "L|litres|litros|liters", "m3", "dam3", "hm3", "km3")
	q("flow_rate", "Flow rate", "cabal|caudal|flow rate|debit", "m3/s", "L/s", "m3/h", "m3/day|m3 dia")
	q("river_flow", "River flow rate", "cabal riu|caudal rio|river flow", "m3/s", "L/s")
	q("canal_flow", "Canal flow rate", "cabal canal|caudal canal|canal flow", "m3/s", "L/s")
	q("design_flow", "Design flow rate", "cabal disseny|caudal de diseno|design flow", "m3/s", "L/s", "m3/day|m3 dia")
	q("oxygen", "Oxygen", "o2|oxigen|oxigeno|oxygen|oxygene", "mg/L")
	q("usable_area", "Usable area", "superficie util|superf cie util|usable area|surface utile", "m2", "ha")
	q("sales_area", "Retail sales area", "superficie de venda|superf cie de venda|sup venda|superficie de venta|sales area", "m2")
	q("residential_area", "Residential area", "superficie residencial|residential area", "m2", "ha", "km2")
	q("built_area", "Built area", "superficie construida|built area", "m2", "ha")
	q("occupied_area", "Occupied area", "superficie ocupada|occupied area", "m2", "ha")
	q("average_area", "Mean area", "sup mitjana|superficie mitjana|superficie media|mean area", "m2", "ha")
	q("irrigated_yield", "Irrigated crop yield", "rendiment en regadiu|rendimiento en regadio|irrigated crop yield", "kg/ha")
	q("rainfed_yield", "Rainfed crop yield", "rendiment en seca|rendiment en sec|rendimiento en secano|rainfed crop yield", "kg/ha")
	q("electricity_consumption", "Electricity consumption", "consum electric|consum electricitat|consumo de electricidad|electricity consumption|consommation electrique", "Wh", "kWh", "MWh", "GWh")
	q("energy_generated", "Energy generated", "energia produeix|energia produida|energia generada|energy generated", "Wh", "kWh", "MWh", "GWh")
	q("self_consumption", "Energy self-consumption", "autoconsum|autoconsumo|self consumption", "Wh", "kWh", "MWh", "GWh")
	q("gross_production", "Gross production", "produccio bruta|producci bruta|produccion bruta|gross production", "kWh", "MWh", "GWh", "t")
	q("net_production", "Net production", "produccio neta|producci neta|produccion neta|net production", "kWh", "MWh", "GWh", "t")
	q("energy_savings", "Energy savings", "energy savings|estalvi energetic|ahorro de energia|ahorro consumo de energia en", "Wh", "kWh", "MWh", "GWh")
	q("avoided_co2", "Avoided carbon dioxide emissions", "emissions estalviades|emisiones evitadas|avoided emissions", "kgCO2|kg co2", "tCO2|t co2")
	q("co2_emissions", "Carbon dioxide emissions", "co2 emissions|emissions co2|emisiones co2", "kgCO2|kg co2", "tCO2|t co2")
	q("carbon_footprint", "Carbon footprint", "carbon footprint|empreinte carbone|petjada de carboni|huella de carbono", "kgCO2e|kg co2e", "tCO2e|t co2e")
	q("rail_carbon_footprint", "Rail carbon footprint", "train empreinte carbone|rail carbon footprint", "kgCO2e|kg co2e", "tCO2e|t co2e")
	q("flight_carbon_footprint", "Air travel carbon footprint", "avion empreinte carbone|flight carbon footprint", "kgCO2e|kg co2e", "tCO2e|t co2e")
	q("energy_per_person", "Energy per person", "energia per habitant|energia por habitante|energy per person", "kWh/person|kWh hab")
	explicit("energy_per_person", "Energy per person", "kWh/person", "kWh hab|kWh per person|kWh habitant|kWh habitante")
	explicit("mass_per_resident", "Mass per resident", "kg/person", "kg habitant|kg hab|kg habitante|kg per person")
	explicit("mass_per_resident_year", "Annual mass per resident", "kg/person/year", "kg hab any total|kg habitante ano|kg person year|kg per person per year")
	explicit("mass_per_resident_day", "Daily mass per resident", "kg/person/day", "kg habitante dia|kg person day|kg per person per day")
	explicit("separate_collection_mass_per_resident_year", "Annual separate collection per resident", "kg/person/year", "kg hab any recollida selectiva|kg habitante ano recogida selectiva|separate collection kg person year")
	q("separate_collection_total", "Total separate collection", "total recollida selectiva|total recogida selectiva|total separate collection", "kg", "t")
	q("municipal_waste_total", "Total municipal waste generated", "generacio residus municipal totals|total residuos municipales generados|municipal waste generated", "kg", "t")
}

// Unit symbols that differ only by case can be many orders of magnitude
// apart. Do not recover SI prefixes from the case-folded search key.
func ambiguousScale(name, unit string) bool {
	// Normalization treats punctuation as spaces. Reject explicit products
	// where a division unit would otherwise match a flattened field name.
	if strings.Contains(unit, "/") && strings.ContainsAny(name, "*×⋅") {
		return true
	}
	switch unit {
	case "MW", "MWh", "EUR/MWh":
		return !strings.Contains(name, "MW")
	case "mg/L", "mg/m3":
		return !strings.Contains(name, "mg")
	case "mm", "mm/h", "mm/day", "mm/min":
		return !strings.Contains(name, "mm")
	case "mbar":
		return !strings.Contains(name, "mbar")
	}
	return false
}
