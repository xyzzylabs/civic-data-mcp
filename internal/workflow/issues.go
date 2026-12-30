package workflow

import "slices"

type issue struct {
	Code    string
	Field   string
	Message string
}

// Providers can supply additional codes and arbitrary text. Give bounded,
// localized guidance from known codes and keep the exact messages in plan.
func (l language) blocked(issues []issue) string {
	if l == "" {
		return "Query blocked. " + issues[0].Message
	}
	t := l.text
	answer := t("No reader ran.", "No se ejecutó ningún lector.", "No s'ha executat cap lector.", "Чтение данных не запускалось.")
	var hints []string
	for _, i := range issues {
		hint := l.action(i)
		if hint != "" && !slices.Contains(hints, hint) {
			hints = append(hints, hint)
			answer += " " + hint
			if len(hints) == 3 {
				break
			}
		}
	}
	return answer + " " + t(
		"See plan.issues for details and available options.",
		"Consulte los detalles y opciones disponibles en plan.issues.",
		"Consulteu els detalls i les opcions disponibles a plan.issues.",
		"Подробности и доступные варианты указаны в plan.issues.",
	)
}

func (l language) action(i issue) string {
	t := l.text
	switch i.Code {
	case "missing_source", "unknown_dataset", "dataset_required", "ambiguous_dataset", "unrecognized_terms":
		return t(
			"Use search_datasets to check local sources and supply explicit dataset IDs.",
			"Busque fuentes locales con search_datasets e indique sus identificadores.",
			"Cerqueu fonts locals amb search_datasets i indiqueu-ne els identificadors.",
			"Проверьте локальные источники через search_datasets и укажите идентификаторы наборов.",
		)
	case "unknown_city", "conflicting_city":
		return t(
			"Select one installed city and its sources.",
			"Seleccione una ciudad disponible y sus fuentes.",
			"Trieu una ciutat disponible i les seves fonts.",
			"Выберите один город с установленными данными и его источники.",
		)
	case "outside_coverage", "period_required", "month_required", "conflicting_month", "invalid_month", "multiple_months", "invalid_year", "multiple_years":
		return t(
			"Choose a single period covered by a local edition.",
			"Elija un solo periodo cubierto por una edición local.",
			"Trieu un sol període cobert per una edició local.",
			"Выберите один период, который покрывает локальная редакция.",
		)
	case "annual_period_required":
		return t(
			"Use a full year and yearly intervals.",
			"Use un año completo e intervalos anuales.",
			"Utilitzeu un any complet i intervals anuals.",
			"Укажите полный год и годовой шаг.",
		)
	case "date_required", "invalid_date", "conflicting_dates":
		return t(
			"Supply one departure date in YYYY-MM-DD format.",
			"Indique una fecha de salida en formato YYYY-MM-DD.",
			"Indiqueu una data de sortida en format YYYY-MM-DD.",
			"Укажите одну дату отправления в формате YYYY-MM-DD.",
		)
	case "unsupported_date", "incompatible_sources":
		return t(
			"Query daily district flows separately.",
			"Consulte por separado los flujos diarios entre distritos.",
			"Consulteu per separat els fluxos diaris entre districtes.",
			"Запросите суточные потоки между районами отдельно.",
		)
	case "ambiguous_edition", "unknown_snapshot", "incompatible_snapshot", "duplicate_pin", "unused_snapshot", "incompatible_pins", "conflicting_district":
		if i.Field == "place" {
			return t(
				"Resolve the place edition or specify a circle directly.",
				"Elija la edición del lugar o defina un círculo.",
				"Trieu l'edició del lloc o definiu un cercle.",
				"Уточните редакцию справочника мест или задайте круг.",
			)
		}
		return t(
			"Select one compatible snapshot for each required source.",
			"Elija una versión compatible de cada fuente necesaria.",
			"Trieu una versió compatible de cada font necessària.",
			"Выберите по одному совместимому снимку для каждого нужного источника.",
		)
	case "invalid_store", "dependency_unavailable":
		return t(
			"Ask the operator to check the local snapshots and dependencies.",
			"Pida al operador que revise las versiones locales y sus dependencias.",
			"Demaneu a l'operador que revisi les versions locals i les dependències.",
			"Попросите оператора проверить локальные снимки и их зависимости.",
		)
	case "partial_release":
		return t(
			"Only a sample is installed. Pin it to inspect the sample or install the full file.",
			"Solo hay una muestra. Seleccione su versión para examinarla o instale el archivo completo.",
			"Només hi ha una mostra. Seleccioneu-ne la versió per examinar-la o instal·leu el fitxer complet.",
			"Есть только выборка. Для её просмотра укажите снимок или установите полный файл.",
		)
	case "clock_required", "road_clock_required":
		return t(
			"Set road_clock to Europe/Madrid only if that local time assumption is justified.",
			"Use Europe/Madrid en road_clock solo si se justifica esa hipótesis de hora local.",
			"Feu servir Europe/Madrid a road_clock només si aquesta hipòtesi d'hora local està justificada.",
			"Указывайте Europe/Madrid в road_clock, только если такое допущение о местном времени обосновано.",
		)
	case "station_required":
		return t(
			"Choose a station from the selected edition.",
			"Elija una estación de la edición seleccionada.",
			"Trieu una estació de l'edició seleccionada.",
			"Выберите станцию из указанной редакции.",
		)
	case "tool_required", "profile_required":
		return t(
			"Ask the operator to enable the required reader on the same store.",
			"Pida al operador que active el lector necesario en el mismo almacén.",
			"Demaneu a l'operador que activi el lector necessari al mateix magatzem.",
			"Попросите оператора подключить нужный инструмент к тому же хранилищу.",
		)
	case "place_required", "place_ambiguous", "place_not_found", "conflicting_area", "area_required", "radius_required", "center_required", "invalid_circle", "invalid_district", "invalid_pairs":
		return t(
			"Check the place, coordinates and distance filters.",
			"Revise el lugar, las coordenadas y los filtros de distancia.",
			"Reviseu el lloc, les coordenades i els filtres de distància.",
			"Уточните место, координаты и ограничения по расстоянию.",
		)
	case "context_required", "geometry_required":
		return t(
			"Check which sources have geometry before applying an area filter.",
			"Compruebe qué fuentes tienen geometría antes de filtrar por zona.",
			"Comproveu quines fonts tenen geometria abans de filtrar per zona.",
			"Перед отбором по территории проверьте, для каких источников доступна геометрия.",
		)
	case "comparison_requested":
		return t(
			"Use compare_periods with two explicit periods and a circle.",
			"Use compare_periods con dos periodos explícitos y un círculo.",
			"Utilitzeu compare_periods amb dos períodes explícits i un cercle.",
			"Передайте в compare_periods два явных периода и круг.",
		)
	case "unsupported_grain", "conflicting_grain", "invalid_join", "pack_scope", "incompatible_filters", "inventory_area", "unsupported_inventory":
		return t(
			"Check which filters and time intervals the selected sources support.",
			"Compruebe qué filtros e intervalos admiten las fuentes elegidas.",
			"Comproveu quins filtres i intervals admeten les fonts triades.",
			"Проверьте, какие фильтры и интервалы поддерживают выбранные источники.",
		)
	case "unused_station", "unused_road_clock":
		return t(
			"Remove the unused station or clock setting.",
			"Quite la estación o el horario sin usar.",
			"Traieu l'estació o l'horari que no s'utilitza.",
			"Уберите лишний параметр станции или часового пояса.",
		)
	case "pack_date_required":
		return t(
			"The table has no declared date column. Omit the period for raw records.",
			"La tabla no declara una columna de fecha. Omita el periodo para ver los registros originales.",
			"La taula no declara cap columna de data. Ometeu el període per veure els registres originals.",
			"Столбец даты не указан. Для просмотра исходных записей уберите период.",
		)
	case "mixed_sources":
		return t(
			"Keep synthetic data separate from publisher data.",
			"Separe los datos sintéticos de los datos del editor.",
			"Separeu les dades sintètiques de les de l'editor.",
			"Используйте синтетические данные отдельно от данных издателя.",
		)
	case "budget_exceeded":
		return t(
			"Reduce the number or size of the selected snapshots.",
			"Reduzca el número o tamaño de las versiones.",
			"Reduïu el nombre o la mida de les versions.",
			"Сократите число или размер снимков.",
		)
	}
	return ""
}
