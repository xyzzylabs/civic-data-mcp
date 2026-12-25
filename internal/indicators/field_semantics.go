package indicators

import (
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
)

// Field annotations are search hints. They carry neither a measurement
// contract nor a claim about what the rows actually contain. Preserve the
// raw field name and the unit as labelled, without converting any values.
var fieldSymbols = strings.NewReplacer(
	"€", " eur ", "%", " percent ", "µ", "u", "μ", "u",
	"°", " deg", "º", " deg", "²", "2", "³", "3", "‰", " permille ",
	"₁", "1", "₂", "2", "₃", "3",
)

func fieldKey(s string) string {
	return catalog.Normalize(fieldSymbols.Replace(s))
}

// Use complete names or complete names with compatible unit suffixes.
// Avoid generic substring tests such as "id" in "humidity", and "km" in
// passenger-km, prices per km, or thresholds in a tariff heading.
var fieldTerms = func() map[string]Measure {
	terms := map[string]Measure{}
	add := func(role, id, label, names string) {
		for _, s := range strings.Split(names, "|") {
			terms[fieldKey(s)] = Measure{ID: id, Label: label, Role: role, Basis: "field_name"}
		}
	}
	quantity := func(id, label, names string, units ...string) {
		add("measurement", id, label, names)
		for _, spec := range units {
			words := strings.Split(spec, "|")
			for _, unit := range words {
				for _, root := range strings.Split(names, "|") {
					terms[fieldKey(root+" "+unit)] = Measure{ID: id, Label: label, Role: "measurement", Basis: "explicit_unit", Unit: words[0]}
				}
			}
		}
	}

	add("identifier", "identifier", "Identifier", "id|objectid|fid|gid|oid|uuid|guid|identificador|identifier|codi|codigo|code|cod")
	add("identifier", "postal_code", "Postal code", "codi postal|codigo postal|postal code|postcode|zip code|addresses zip code")
	add("identifier", "municipality_code", "Municipality code", "codi municipi|codigo municipio|municipality code|codi mun|id mun")
	add("identifier", "district_code", "District code", "codi districte|codigo distrito|district code|addresses district id")
	add("identifier", "neighbourhood_code", "Neighbourhood code", "codi barri|codigo barrio|neighborhood code|neighbourhood code|addresses neighborhood id")
	add("identifier", "organisation_code", "Organisation code", "codi ens|institution id")
	add("identifier", "station_code", "Station code", "station id|station code|codi estacio|codigo estacion|id estacion|id estacio")
	add("dimension", "municipality", "Municipality", "municipi|municipio|municipality|nom municipi|nombre municipio|municipality name|commune|addresses town")
	add("dimension", "district", "District", "districte|distrito|district|nom districte|nombre distrito|district name|addresses district name")
	add("dimension", "neighbourhood", "Neighbourhood", "barri|barris|barrio|neighborhood|neighbourhood|nom barri|nombre barrio|addresses neighborhood name")
	add("dimension", "county", "County", "comarca|nom comarca|county")
	add("dimension", "province", "Province", "provincia|province|nom provincia")
	add("dimension", "region", "Region", "regio|region|nom regio")
	add("dimension", "territory", "Territory", "territory|territori|territorio")
	add("dimension", "census_section", "Census section", "seccio censal|seccion censal|census section")
	add("dimension", "sex", "Sex", "sexe|sexo|sex")
	add("dimension", "age", "Age or age group", "edat|edad|age|age group|grup edat")
	add("dimension", "indicator", "Indicator", "indicator|indicador")
	add("dimension", "concept", "Concept", "concept|concepte|concepto")
	add("dimension", "series", "Series", "series|serie")
	add("dimension", "unit", "Unit descriptor", "indicator unit|concept unit|unit|unitat|unidad|measurement unit|unit of measure|unitat de mesura|unidad de medida")
	add("dimension", "category", "Statistical dimension", "category code|dimensio|dimension")
	add("time", "year", "Year", "any|anyo|ano|anno|year|annee|intany")
	add("time", "month", "Month", "mes|month|mois|nom mes")
	add("time", "quarter", "Quarter", "quarter|trimestre")
	add("time", "semester", "Semester", "semester|semestre")
	add("time", "week", "Week", "week|setmana|semana")
	add("time", "day", "Day", "dia|day|jour")
	add("time", "hour", "Hour", "hour|hora|heure")
	add("time", "period", "Period", "periode|period|periodo")
	add("time", "date", "Date", "date|fecha|data referencia|dateobserved")
	add("time", "timestamp", "Time label", "time|timestamp|datetime|data hora|fecha hora|date time|instant")
	add("time", "start_date", "Start date", "start date|fecha inicio|data inici|date debut")
	add("time", "end_date", "End date", "end date|fecha fin|data fi|data final|date fin")
	add("time", "created", "Creation time", "created|created date|created at|dc date created")
	add("time", "modified", "Modification time", "modified|updated at|modified date|last edited date|data actualitzacio")
	add("time", "published", "Publication date", "dc date issued|data publicacio|data pub|fecha publicacion|publication date")
	add("geometry", "geometry", "Spatial representation", "geometry|geom|the geom|geometria|geo shape|geo point 2d|geojson|wkt|geocoded column|georeferencia|georefer ncia|coordinates|coordenades|coordenadas")
	add("geometry", "latitude", "Latitude", "latitude|latitud|lat|geo epgs 4326 lat|geo epsg 4326 lat|stop lat|shape pt lat")
	// 'longitud' alone may instead be a length. X and Y alone lack a CRS or even a spatial meaning.
	add("geometry", "longitude", "Longitude", "longitude|lon|lng|geo epgs 4326 lon|geo epsg 4326 lon|stop lon|shape pt lon")
	for _, axis := range []string{"x", "y"} {
		for _, ref := range []string{"utm", "wgs84", "etrs89", "l93", "coord", "geo epgs 25831", "geo epsg 25831", "geo epgs 4326", "geo epsg 4326", "coordenades utm", "coordenades geo"} {
			add("geometry", "coordinate_"+axis, "Coordinate "+strings.ToUpper(axis), axis+" "+ref+"|"+ref+" "+axis)
		}
		add("geometry", "coordinate_"+axis, "Coordinate "+strings.ToUpper(axis), axis+"utm|utm"+axis)
	}
	add("category", "status", "Status", "status|estat|estado|state")
	add("category", "type", "Type", "type|tipus|tipo|tipologia|modalitat|modality")
	add("category", "category", "Category", "category|categoria|subcategoria|subcategory|values category|grup|group|sector|secondary filters tree|values outstanding")
	add("record", "name", "Name", "nom|name|nom ens|institution name|nom estacio|station name")
	add("record", "title", "Title", "titol|titulo|title|dc title")
	add("record", "description", "Description", "description|descripcio|descripcion|descripci|values description|dc description|observacions|observaciones|resum|summary")
	add("record", "address", "Address", "address|adreca|adre a|direccion|addresses main address|addresses start street number|addresses end street number|addresses road name")
	add("record", "contact", "Contact", "email|e mail|correu electronic|correu electr nic|telefon|telefono|tel fon|phone|fax")
	add("record", "url", "Web reference", "url|web|website|enllac|enlace|link")
	add("record", "schedule", "Schedule", "timetable|horari|horario|schedule")
	add("record", "value", "Value with unspecified measure", "value|valor|valeur|values value")
	add("record", "total", "Total with unspecified measure", "total|totaux|total mensual|total anual")
	add("record", "amount", "Amount with unspecified measure", "import|importe|amount|cantidad|quantitat")
	add("record", "scale_factor", "Scale factor", "scale factor|factor escala")

	const temp = "degC|deg c|c|celsius"
	quantity("temperature", "Temperature", "temperature|temperatura", temp, "degF|deg f|f|fahrenheit", "K|kelvin")
	quantity("air_temperature", "Air temperature", "air temperature|temperatura de l aire|temperatura del aire|temperature de l air", temp, "degF|deg f|f|fahrenheit", "K|kelvin")
	quantity("water_temperature", "Water temperature", "water temperature|temperatura de l aigua|temperatura del agua|temperature de l eau", temp, "degF|deg f|f|fahrenheit", "K|kelvin")
	quantity("precipitation", "Precipitation", "precipitation|precipitacio|precipitacion|rain|rainfall|pluja|lluvia", "mm", "cm", "mm/h|mm hora|mm hour", "mm/day|mm dia", "mm/min")
	quantity("relative_humidity", "Relative humidity", "relative humidity|humitat relativa|humedad relativa", "%|percent|pct", "fraction")
	quantity("wind_speed", "Wind speed", "wind speed|velocitat del vent|velocidad del viento", "m/s", "km/h|kmh")
	quantity("noise_level", "Noise level", "noise|noise level|soroll|ruido|nivell sonor|nivel sonoro", "dB", "dB(A)|dba")
	quantity("laeq", "Equivalent continuous sound level", "laeq|l aeq", "dB", "dB(A)|dba")
	for _, spec := range []string{"NO|nitric oxide", "NOx|nitrogen oxides", "H2S|hydrogen sulfide", "NO2|NO 2|nitrogen dioxide|dioxid de nitrogen|dioxido de nitrogeno|dioxyde d azote", "SO2|SO 2|sulfur dioxide|dioxid de sofre|dioxido de azufre|dioxyde de soufre", "O3|O 3|ozone|ozo|ozono", "PM10|PM 10", "PM2.5|PM25|PM 25|PM 2.5|PM 2P5", "PM1|PM 1", "CO", "CO2|CO 2|carbon dioxide"} {
		p, _, _ := strings.Cut(spec, "|")
		quantity(strings.ReplaceAll(strings.ToLower(p), ".", ""), p, spec, "ng/m3", "ug/m3", "mg/m3", "ppm", "ppb")
	}
	quantity("area", "Area", "area|surface|superficie|superf cie|sup|superf|shape area|st area shape", "m2|square metres|square meters|metres quadrats|metros cuadrados", "km2|square kilometres", "ha|hectares|hectarees|hectareas")
	quantity("length", "Length", "length|longitud|shape leng|shape length|st length shape", "mm", "cm", "m|metres|metros|meters", "km|kilometres|kilometers|quilometres|kilometros")

	quantity("perimeter", "Perimeter", "perimeter|perimetre|perimetro|st perimeter shape", "m", "km")
	quantity("distance", "Distance", "distance|distancia", "mm", "cm", "m|metres|metros|meters", "km|kilometres|kilometers|quilometres|kilometros")
	quantity("duration", "Duration", "duration|durada|duracion|travel time|temps de viatge|tiempo de viaje", "s|sec|seconds|segons|segundos", "min|minutes|minuts|minutos", "h|hours|hores|horas")
	quantity("speed", "Speed", "speed|velocitat|velocidad", "m/s", "km/h|kmh")
	quantity("energy", "Energy", "energy|energia|energia final", "Wh", "kWh", "MWh", "GWh", "TWh")
	quantity("power", "Power", "power|potencia|pot ncia", "W", "kW", "MW", "GW")
	quantity("consumption", "Consumption", "consumption|consum|consumo", "Wh", "kWh", "MWh", "GWh", "TWh", "m3")
	quantity("price", "Price", "price|preu|precio|prix", "EUR|euros|euro", "EUR/kWh", "EUR/MWh")
	quantity("income", "Income", "income|ingresos|ingressos", "EUR|euros|euro")
	quantity("boardings", "Passenger boardings", "boardings|viajeros subidos|passengers boarding|pujades")
	quantity("alightings", "Passenger alightings", "alightings|viajeros bajados|passengers alighting|baixades")
	quantity("bikes_available", "Bikes available", "num bikes available|bikes available")
	quantity("docks_available", "Docks available", "num docks available|docks available")
	quantity("voters", "Voters", "voters|votants|votantes")
	quantity("votes", "Votes", "votes|vots|votos|vots totals|votstotals|total vots|num vots|nre vots")
	quantity("invalid_votes", "Invalid votes", "vots nuls|votsnuls|votos nulos|invalid votes")
	quantity("blank_votes", "Blank votes", "vots blancs|vots en blanc|votsenblanc|votos en blanco|blank votes")
	quantity("count", "Count", "count|recompte|recuento|row count")
	quantity("population", "Population", "population|habitants|habitantes|poblacio oficial|population count")
	for _, v := range []struct{ id, label, unit, names string }{
		{"area", "Area", "ha", "ha"},
		{"amount", "Monetary amount", "EUR", "import euros|import eur|importe euros|valor eur|amount eur"},
		{"amount", "Monetary amount", "million EUR", "milions euros|imports milions eur|en millions d euros|milions eur|millones de euros"},
		{"amount_per_person", "Amount per resident", "EUR/person", "euros habitant|eur per resident|euros habitante"},
		{"train_distance", "Train distance", "train-km", "tren km|train km"},
		{"passenger_distance", "Passenger distance", "passenger-km", "viajeros km|voyageurs km|passenger km"},
		{"freight_distance", "Freight transport", "t-km", "tonnes km|toneladas km|tonne km"},
		{"mass_per_resident_day", "Daily mass per resident", "kg/person/day", "kg hab dia"},
		{"mass_per_resident_year", "Annual mass per resident", "kg/person/year", "kg hab any"},
		{"share", "Share", "%", "distribucio percent"},
		{"monthly_change", "Monthly change", "%", "variacio mensual percent"},
	} {
		for _, n := range strings.Split(v.names, "|") {
			terms[n] = Measure{ID: v.id, Label: v.label, Role: "measurement", Basis: "explicit_unit", Unit: v.unit}
		}
	}
	expandVocabulary(terms, add, quantity)
	// A survey weight need not be a mass, a volume can be a book,
	// self-consumption can refer to livestock and ingressos can mean
	// either income or hospital admissions. Keep only qualified
	// labels when a bare word has several plausible interpretations.
	for _, ambiguous := range []string{
		"area", "sup", "superf", "co", "no", "longitud",
		"weight", "pes", "peso", "volum", "volumen", "volume",
		"autoconsum", "autoconsumo", "self consumption", "ingressos", "ingresos",
	} {
		delete(terms, ambiguous)
	}
	return terms
}()

func fieldSemantic(name, declaredType string) Measure {
	k := fieldKey(name)
	if m, ok := fieldTerms[k]; ok {
		// Preserve SI case distinctions lost in the lookup key.
		if ambiguousScale(name, m.Unit) {
			return Measure{ID: "unknown", Label: "Unclassified field", Field: name, Role: "unknown", Basis: "unclassified"}
		}
		m.Field = name
		return m
	}
	result := func(id, label, role string) Measure {
		return Measure{ID: id, Label: label, Field: name, Role: role, Basis: "field_name"}
	}
	switch {
	case strings.HasPrefix(k, "dc identifier "), strings.HasPrefix(k, "id "), strings.HasSuffix(k, " id"), strings.HasPrefix(k, "codi "), strings.HasPrefix(k, "codigo "), strings.HasPrefix(k, "code "), strings.HasPrefix(k, "cod "), strings.HasSuffix(k, " code"), strings.HasPrefix(k, "computed region "):
		return result("identifier", "Identifier", "identifier")
	case strings.HasPrefix(k, "dc "):
		return result("document_metadata", "Document metadata", "record")
	case strings.HasSuffix(k, " label"), strings.HasSuffix(k, " name"), strings.HasPrefix(k, "nom "), strings.HasPrefix(k, "description "), strings.HasPrefix(k, "descripcio "), strings.HasPrefix(k, "descripcion "):
		return result("label", "Display label", "record")
	case strings.HasPrefix(k, "tipus "), strings.HasPrefix(k, "tipo "), strings.HasPrefix(k, "type "), strings.HasSuffix(k, " type"):
		return result("type", "Type", "category")
	case strings.HasSuffix(k, " date"), strings.HasPrefix(k, "fecha "):
		return result("date", "Date", "time")
	}
	switch catalog.Normalize(declaredType) {
	case "date", "timestamp", "datetime", "calendar date", "time", "timestamp with time zone", "timestamp without time zone":
		return result("temporal_field", "Temporal field", "time")
	case "point", "multipoint", "geo point 2d", "geo shape", "geometry", "geography", "polygon", "multipolygon", "multiline", "line", "linestring", "multilinestring":
		return result("geometry", "Spatial representation", "geometry")
	case "category", "boolean", "checkbox":
		return result("category", "Category", "category")
	case "url":
		return result("url", "Web reference", "record")
	}
	return Measure{ID: "unknown", Label: "Unclassified field", Field: name, Role: "unknown", Basis: "unclassified"}
}
