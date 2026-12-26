package indicators

import (
	"slices"
	"strings"
)

// Recognize full phrases before broader catalog terms such as consumption,
// dwellings or waste. Unconsumed tokens are still checked by interpret.
var aggregateAliases = []struct{ id, phrases string }{
	{"natural_gas_consumption", "natural gas consumption|consumption of natural gas|consum de gas natural|consumo de gas natural|потребление природного газа|потреблении природного газа|расход природного газа"},
	{"vacant_tax_dwellings", "vacant housing tax dwellings|vacant homes declared for tax|habitatges declarats ihb|viviendas declaradas ihb|пустующие квартиры по налогу"},
	{"vacant_tax_holders", "vacant housing tax holders|tenidors ihb|tenedores ihb|плательщики налога на пустующее жилье"},
	{"vacant_tax_area", "vacant housing tax area|superficie util ihb|площадь пустующего жилья по налогу"},
	{"disability_degree_total", "disability total by degree|disability total in the degree series|persones amb discapacitat per grau|personas con discapacidad por grado|число людей с инвалидностью по степени"},
	{"disability_type_total", "disability total by type|disability total in the type series|persones amb discapacitat per tipologia|personas con discapacidad por tipologia|число людей с инвалидностью по типу"},
	{"public_school_teachers", "public school teachers|public school teaching staff|personal docent en centres publics|docentes en centros publicos|учителя государственных школ|учителей государственных школ"},
	{"subsidized_eso_students", "subsidized eso students|alumnes eso concertats|alumnos eso concertados|ученики eso в субсидируемых школах"},
	{"school_enrollment", "school enrollment|school enrolment|alumnes matriculats|alumnos matriculados|зачисления в школы"},
	{"average_monthly_rent", "average monthly rent|mean monthly rent|lloguer mitja mensual|alquiler medio mensual|средняя месячная аренда"},
	{"cat112_calls", "cat112 operational calls|operational calls to cat112|trucades operatives cat112|llamadas operativas cat112|оперативные звонки cat112"},
	{"retail_establishments", "retail establishments|establiments comercials|establecimientos comerciales|торговые предприятия"},
	{"sales_area", "retail sales area|sales area|superficie de venda|superficie de venta|торговая площадь"},
	{"gross_production", "gross electricity production|gross production|produccio bruta|produccion bruta|валовая выработка электроэнергии"},
	{"net_production", "net electricity production|net production|produccio neta|produccion neta|чистая выработка электроэнергии"},
	{"self_consumption", "energy self consumption|electricity self consumption|autoconsum electric|autoconsumo electrico|самопотребление электроэнергии"},
	{"power", "installed electric power|installed power|potencia instalada|potencia instal lada|установленная мощность"},
	{"protected_housing_starts", "protected housing starts|habitatges amb proteccio oficial iniciats|viviendas protegidas iniciadas"},
	{"protected_housing_completions", "protected housing completions|habitatges amb proteccio oficial acabats|viviendas protegidas terminadas"},
	{"housing_starts", "housing starts|habitatges iniciats|viviendas iniciadas|начало строительства жилья"},
	{"housing_completions", "housing completions|habitatges acabats|viviendas terminadas|ввод жилья"},
	{"neighborhood_population", "population by neighborhood|population by neighbourhood|poblacio per barri|poblacion por barrio|население по кварталам"},
	{"neighborhood_density", "population density by neighborhood|population density by neighbourhood|densitat de poblacio per barri|densidad de poblacion por barrio|плотность населения по кварталам"},
	{"collected_waste_mass", "waste collected by fraction|recollida de residus per fraccio|residuos recogidos por fraccion|сбор отходов по фракциям"},
	{"net_income_per_person", "mean net income per person|average net income per person|renta neta media por persona|renda neta mitjana per persona|средний чистый доход на человека"},
	{"net_income_per_household", "mean net income per household|average net income per household|renta neta media por hogar|renda neta mitjana per llar|средний чистый доход на домохозяйство"},
}

func aggregateIntent(text string, use func(string, ...string)) string {
	for _, a := range slices.Concat(aggregateAliases, fixedAliases(), extraAliases()) {
		for _, phrase := range strings.Split(a.phrases, "|") {
			if hasPhrase(text, phrase) {
				text = removePhrase(text, phrase)
				switch a.id {
				case "natural_gas_consumption":
					use(a.id, "sector sectors sectores секторам kwh pcs", yearWords)
				case "cat112_calls":
					use(a.id, "type types tipus tipo tipos типам", monthWords)
				default:
					use(a.id)
				}
			}
		}
	}
	return text
}
