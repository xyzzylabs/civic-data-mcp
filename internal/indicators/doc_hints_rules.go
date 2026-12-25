package indicators

import (
	"cmp"
	"slices"
	"strings"
)

// Phrases are assertions in the documentation, not conversions, inferred
// units or aliases of operator-reviewed method identifiers. Isolated words
// such as "media", "registration" or "annual" are not sufficient.
var docRules = func() map[string][]docRule {
	rules := map[string][]docRule{}
	add := func(axis, value, phrases string) {
		for _, phrase := range strings.Split(phrases, "|") {
			words := strings.Fields(phrase)
			rules[words[0]] = append(rules[words[0]], docRule{axis, value, words})
		}
	}
	add("method", "survey", "survey data|survey results|survey of|survey on|survey responses|household survey|enquesta de|enquesta sobre|dades de l enquesta|resultats de l enquesta|encuesta de|encuesta sobre|mediante encuestas|datos de la encuesta|enquete statistique|enquete annuelle|resultats de l enquete")
	add("method", "census", "population census|census data|census of population|cens de poblacio|cens d habitatges|censo de poblacion|censo de viviendas|recensement de la population")
	add("method", "population_register", "municipal population register|census register|municipal register of inhabitants|padro municipal d habitants|padro continu municipal d habitants|padron municipal de habitantes|registre de population")
	add("method", "tourism_register", "registre de turisme de catalunya|registro de turismo de cataluna|tourism register of catalonia|registre du tourisme de catalogne")
	add("method", "education_register", "registre de centres docents|registro de centros docentes|register of educational centres|registre des etablissements scolaires")
	add("method", "administrative_register", "administrative records|administrative register|registres administratius|registre administratiu|registros administrativos|registro administrativo|registres administratifs|registre administratif")
	add("method", "ghg_protocol", "ghg protocol|greenhouse gas protocol")
	add("method", "automatic_monitoring", "automatic monitoring stations|automatic measurement stations|automatic monitoring sites|punts de mesurament automatics|estacions meteorologiques automatiques|estaciones meteorologicas automaticas|estaciones de medicion automaticas|stations de mesure automatiques")
	add("method", "model_estimate", "model estimates|model based estimates|modelled estimates|estimacions del model|estimacions basades en models|estimaciones del modelo|estimaciones basadas en modelos|estimations du modele")
	add("method", "agricultural_declaration", "declaracio unica agraria|declaracion unica agraria")
	add("operation", "weighted_arithmetic_mean", "weighted arithmetic mean|mitjana aritmetica ponderada|media aritmetica ponderada|moyenne arithmetique ponderee")
	add("operation", "arithmetic_mean", "arithmetic mean|mitjana aritmetica|media aritmetica|moyenne arithmetique")
	add("operation", "weighted_mean", "weighted mean|weighted average|mitjana ponderada|media ponderada|moyenne ponderee")
	add("operation", "mean", "mean of|average of|average gross|average tax|average annual|average monthly|average daily|mean temperature|mitjana de|mitjana del|mitjana dels|valor mitja|temperatura mitjana|media de los valores|media de las mediciones|valor medio|temperatura media|moyenne de|moyenne des|valeur moyenne|moyenne brute")
	add("operation", "median", "median of|median income|median tax|median value|mediana de|mediana del|mediana dels|valor mediano|mediane des|valeur mediane|valeurs medianes")
	add("operation", "sum", "sum of|suma de|suma del|suma dels|suma total|sumatori de|sumatori dels|somme des valeurs|somme des|somme de")
	add("operation", "minimum", "minimum value|minimum of|valor minim|valor minimo|valeur minimale")
	add("operation", "maximum", "maximum value|maximum of|valor maxim|valor maximo|valeur maximale")
	add("operation", "distinct_count", "distinct count|count distinct|recompte de valors diferents|recuento de valores distintos|nombre de valeurs distinctes")
	add("operation", "row_count", "row count|recompte de files|recuento de filas|nombre de lignes")

	// Only count named entities. A number can also be a code, a date
	// or a contact field. The operation does not imply distinctness.
	for _, name := range strings.Fields("dones persones participants places policies centres victimes grups casos vehicles trucades vots votants") {
		add("operation", "count", "nombre de "+name+"|nombre total de "+name)
	}
	for _, name := range strings.Fields("homes alumnes habitants habitatges expedients inscripcions establiments accessos usuaris escoles entitats") {
		add("operation", "count", "nombre d "+name+"|nombre total d "+name)
	}
	add("operation", "count", "number of people|number of persons|number of residents|number of households|number of students|number of vehicles|numero de personas|numero de habitantes|numero de alumnos|numero de viviendas|numero de vehiculos|nombre de personnes|nombre de menages|nombre d eleves|nombre de vehicules")

	// Update cadence and access dates are not observation grain.
	for _, period := range []struct{ id, en, ca, es, fr string }{
		{"hour", "hourly", "horaries", "horarios", "horaires"},
		{"day", "daily", "diaries", "diarios", "journalieres"},
		{"week", "weekly", "setmanals", "semanales", "hebdomadaires"},
		{"month", "monthly", "mensuals", "mensuales", "mensuelles"},
		{"quarter", "quarterly", "trimestrals", "trimestrales", "trimestrielles"},
		{"year", "annual", "anuals", "anuales", "annuelles"},
	} {
		add("grain", period.id, period.en+" data|"+period.en+" observations|"+period.en+" measurements|"+period.en+" totals|dades "+period.ca+"|dades agregades "+period.ca+"|observacions "+period.ca+"|datos "+period.es+"|datos agregados "+period.es+"|donnees "+period.fr+"|observations "+period.fr)
	}
	add("grain", "hour", "informacio agregada horaria|valors horaris|valores horarios|valeurs horaires")
	add("grain", "day", "informacio agregada diaria|valors diaris|valores diarios|valeurs journalieres")
	add("grain", "month", "periode mensual|periodo mensual|informacio agregada mensual|valors mensuals|valores mensuales|valeurs mensuelles")
	add("grain", "year", "periode anual|periodo anual|yearly data|yearly observations|informacio agregada anual|valors anuals|valores anuales|valeurs annuelles")

	add("scope", "municipality", "municipality level|municipal level|by municipality|per municipi|per municipis|agregada per municipi|agregades per municipi|a nivell municipal|por municipio|por municipios|a nivel municipal|par commune|par communes")
	add("scope", "district", "district level|by district|per districtes|per districte|a nivell de districte|por distrito|por distritos|par arrondissement")
	add("scope", "province", "province level|by province|per provincies|per provincia|por provincias|por provincia|par province")
	add("scope", "county", "by county|per comarques|per comarca|a nivell comarcal|por comarcas|por comarca")

	add("quality", "provisional", "provisional data|preliminary results|provisional results|dades provisionals|resultats provisionals|datos provisionales|resultados provisionales|donnees provisoires|resultats provisoires")
	add("quality", "validated", "validated data|validated measurements|dades validades|mesures validades|datos validados|mediciones validadas|donnees validees|mesures validees")
	add("quality", "final", "final data|final results|dades definitives|resultats definitius|datos definitivos|resultados definitivos|donnees definitives|resultats definitifs")
	add("quality", "statistical_disclosure_control", "statistical disclosure control|statistical confidentiality|per motius de secret estadistic no es mostren|secret estadistic|secreto estadistico|secret statistique")

	add("denominator", "per_capita", "per capita")
	add("denominator", "per_person", "per person|per persona|por persona|par personne")
	add("denominator", "per_resident", "per resident|per inhabitant|per habitant|por habitante|par habitant")
	add("denominator", "per_household", "per household|per llar|por hogar|par menage")
	add("denominator", "per_consumption_unit", "per unit of consumption|per unitat de consum|por unidad de consumo|par unite de consommation")
	add("denominator", "absolute", "absolute terms|termes absoluts|terminos absolutos|termes absolus")
	for _, bucket := range rules {
		slices.SortStableFunc(bucket, func(a, b docRule) int { return cmp.Compare(len(b.words), len(a.words)) })
	}
	return rules
}()
