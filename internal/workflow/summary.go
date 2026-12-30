package workflow

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Only local templates are translated. Keep input labels, identifiers and
// the planner and reader payloads verbatim. Empty preserves the original UI.
type language string

func (l language) text(en, es, ca, ru string) string {
	switch l {
	case "es":
		return es
	case "ca":
		return ca
	case "ru":
		return ru
	}
	return en
}

func (l language) summarize(tool string, m map[string]any) (string, string) {
	t := l.text
	var lines []string
	add := func(label string, value any) {
		switch v := value.(type) {
		case string:
			if v != "" {
				lines = append(lines, label+" | "+escape(v))
			}
		case int, json.Number:
			lines = append(lines, fmt.Sprint(label, " | ", value))
		case bool:
			if l == "" {
				lines = append(lines, fmt.Sprint(label, " | ", v))
			} else if v {
				lines = append(lines, label+" | "+t("Yes", "Sí", "Sí", "Да"))
			} else {
				lines = append(lines, label+" | "+t("No", "No", "No", "Нет"))
			}
		}
	}
	count := func(k string) int { rows, _ := m[k].([]any); return len(rows) }
	value := func(k string) string {
		if v, ok := m[k].(json.Number); ok {
			return v.String()
		}
		return t("unknown", "sin dato", "sense dades", "неизвестно")
	}
	summary, _ := m["summary"].(map[string]any)
	pageRows := t("Rows on page", "Filas en la página", "Files a la pàgina", "Строк на странице")
	var answer, limit string
	switch tool {
	case "join_sources":
		req, _ := m["request"].(map[string]any)
		if l != "" && req["grain"] == "snapshot" {
			answer = fmt.Sprintf(t(
				"The spatial inventory contains %d layers.",
				"El inventario espacial contiene %d capas.",
				"L'inventari espacial conté %d capes.",
				"В пространственной выборке слоёв — %d.",
			), count("layers"))
			add(t("Layers", "Capas", "Capes", "Слои"), count("layers"))
			limit = t(
				"Check each edition's dates before inferring historical presence.",
				"Verifique las fechas de cada edición antes de inferir la presencia histórica.",
				"Comproveu les dates de cada edició abans d'inferir la presència històrica.",
				"Проверьте даты каждой редакции, прежде чем судить о наличии объектов в прошлом.",
			)
			break
		}
		answer = fmt.Sprintf(t(
			"All aligned layers reported in %s of %s time buckets.",
			"Todas las capas alineadas tienen registros en %s de %s intervalos.",
			"Totes les capes alineades tenen registres en %s de %s intervals.",
			"Записи по всем совмещённым слоям есть в %s из %s интервалов.",
		), value("joint_buckets"), value("buckets"))
		add(t("Joint buckets", "Intervalos comunes", "Intervals comuns", "Общие интервалы"), m["joint_buckets"])
		add(t("Total buckets", "Total de intervalos", "Total d'intervals", "Всего интервалов"), m["buckets"])
		add(t("With complete weather", "Con meteorología completa", "Amb meteorologia completa", "С полными метеоданными"), m["joint_with_complete_weather"])
		limit = t(
			"Check coverage per layer. Shared intervals can contain gaps.",
			"Compruebe la cobertura de cada capa. Puede haber lagunas en los intervalos comunes.",
			"Comproveu la cobertura de cada capa. Hi pot haver buits als intervals comuns.",
			"Проверьте покрытие каждого слоя. Даже в общих интервалах возможны пропуски.",
		)
		if req["road_clock"] == "Europe/Madrid" {
			limit += " " + t(
				"Road timestamps assume Europe/Madrid.",
				"Para el tráfico se supone el horario de Europe/Madrid.",
				"Per al trànsit s'assumeix l'horari d'Europe/Madrid.",
				"Для дорожных данных принят часовой пояс Europe/Madrid.",
			)
		}
	case "query_data":
		answer = fmt.Sprintf(t(
			"%s of %s source rows matched.",
			"Coinciden %s de %s filas de origen.",
			"Coincideixen %s de %s files d'origen.",
			"Условиям соответствуют %s из %s строк исходной таблицы.",
		), value("matched_rows"), value("total_rows"))
		add(t("Dataset", "Conjunto de datos", "Conjunt de dades", "Набор данных"), m["dataset_id"])
		add(t("Matched rows", "Filas coincidentes", "Files coincidents", "Подходящие строки"), m["matched_rows"])
		if n := count("groups"); n > 0 {
			add(t("Groups on page", "Grupos en la página", "Grups a la pàgina", "Групп на странице"), n)
		} else {
			add(pageRows, count("rows"))
		}
		if value("matched_rows") == "0" {
			limit = t(
				"Check the edition and filters before concluding that data are absent.",
				"Revise la edición y los filtros antes de concluir que faltan datos.",
				"Reviseu l'edició i els filtres abans de concloure que falten dades.",
				"Прежде чем делать вывод об отсутствии данных, проверьте редакцию и фильтры.",
			)
		}
	case "get_geojson":
		answer = fmt.Sprintf(t(
			"%s features matched. This page contains %d.",
			"Coinciden %s elementos. Esta página contiene %d.",
			"Coincideixen %s elements. Aquesta pàgina en conté %d.",
			"Найдено объектов — %s. На этой странице — %d.",
		), value("matched"), count("features"))
		add(t("Matched", "Coincidencias", "Coincidències", "Найдено"), m["matched"])
		add(t("Unlocated", "Sin ubicación", "Sense ubicació", "Без координат"), m["unlocated"])
		add(t("Features on page", "Elementos en la página", "Elements a la pàgina", "Объектов на странице"), count("features"))
		limit = t(
			"Check missing coordinates and the dates of the locations.",
			"Revise las coordenadas ausentes y las fechas de las ubicaciones.",
			"Reviseu les coordenades absents i les dates de les ubicacions.",
			"Проверьте пропуски координат и даты, на которые известны местоположения.",
		)
	case "get_weather_coverage":
		answer = fmt.Sprintf(t(
			"The weather query covers %s requested hours.",
			"La consulta meteorológica abarca %s horas.",
			"La consulta meteorològica cobreix %s hores.",
			"Запрошено часов с метеоданными — %s.",
		), value("hours"))
		add(t("Requested hours", "Horas solicitadas", "Hores sol·licitades", "Запрошено часов"), m["hours"])
		stations, _ := m["stations"].([]any)
		for _, v := range stations {
			s, _ := v.(map[string]any)
			name, _ := s["weather_station"].(string)
			add(t("Complete hours", "Horas completas", "Hores completes", "Часов с полными данными")+" ("+escape(name)+")", s["complete_hours"])
			if len(stations) == 1 {
				if complete, ok := s["complete_hours"].(json.Number); ok {
					answer = fmt.Sprintf(t(
						"Weather data were complete in %s of %s requested hours.",
						"Hay datos meteorológicos completos en %s de %s horas.",
						"Hi ha dades meteorològiques completes en %s de %s hores.",
						"Полные метеоданные есть за %s из %s запрошенных часов.",
					), complete.String(), value("hours"))
				}
			}
		}
		limit = t(
			"Exclude hours with missing precipitation when counting dry hours.",
			"Excluya las horas sin datos de precipitación al contar las horas secas.",
			"Excloeu les hores sense dades de precipitació en comptar les hores seques.",
			"При подсчёте сухих часов исключите часы без данных об осадках.",
		)
		if model, ok := m["reanalysis"].(map[string]any); ok {
			add(t("Reanalysis model", "Modelo de reanálisis", "Model de reanàlisi", "Модель реанализа"), model["model"])
			limit = t("These are model estimates.", "Son estimaciones de un modelo.", "Són estimacions d'un model.", "Это модельные оценки.") + " " + limit
		}
	case "read_traffic":
		answer = fmt.Sprintf(t(
			"Current observations were available in %s of %s expected hours.",
			"Hay observaciones del estado actual en %s de %s horas previstas.",
			"Hi ha observacions de l'estat actual en %s de %s hores previstes.",
			"Данные о фактической ситуации есть за %s из %s ожидаемых часов.",
		), value("current_hours"), value("expected_hours"))
		add(t("Current hours", "Horas con observaciones", "Hores amb observacions", "Часов с наблюдениями"), m["current_hours"])
		add(t("Missing hours", "Horas sin observación actual", "Hores sense observació actual", "Часов без фактических наблюдений"), m["missing_hours"])
		add(t("Current rows", "Filas de estado actual", "Files d'estat actual", "Строк с фактическим состоянием"), summary["current_rows"])
		if l != "" {
			add(t("Rows excluded by the clock rule", "Filas excluidas por horario", "Files excloses per horari", "Строк исключено из-за времени"), m["excluded_clock_rows"])
		}
		limit = t(
			"The reader assumes Europe/Madrid and excludes ambiguous local times.",
			"Se supone Europe/Madrid y se excluyen las horas locales ambiguas.",
			"S'assumeix Europe/Madrid i s'exclouen les hores locals ambigües.",
			"Принят часовой пояс Europe/Madrid. Записи с неоднозначным местным временем исключены.",
		)
	case "read_mobility_gauges":
		answer = fmt.Sprintf(t(
			"The gauge query returned %d rows on this page.",
			"La consulta de aforos devuelve %d filas en esta página.",
			"La consulta d'aforaments retorna %d files en aquesta pàgina.",
			"Строк по пунктам учёта на этой странице — %d.",
		), count("rows"))
		add(t("Gauges", "Puntos de aforo", "Punts d'aforament", "Пункты учёта"), summary["gauges"])
		add(t("Numeric entries", "Valores numéricos", "Valors numèrics", "Числовые значения"), summary["numeric"])
		add(pageRows, count("rows"))
		limit = t(
			"Use monthly profiles by day type only for context. Hourly counts are unavailable here.",
			"Use los perfiles mensuales por tipo de día solo como contexto. Aquí no hay recuentos horarios.",
			"Utilitzeu els perfils mensuals per tipus de dia només com a context. Aquí no hi ha recomptes horaris.",
			"Месячные профили по типам дней дают только контекст. Почасовых замеров здесь нет.",
		)
	case "read_mobility_flows":
		answer = fmt.Sprintf(t(
			"This page contains %d district flow cells. Unreported cells are unknown.",
			"Esta página contiene %d celdas de flujos entre distritos. Se desconocen los valores sin publicar.",
			"Aquesta pàgina conté %d cel·les de fluxos entre districtes. Es desconeixen els valors sense publicar.",
			"Ячеек потоков между районами на странице — %d. Неопубликованные значения неизвестны.",
		), count("rows"))
		add(t("Partial", "Parcial", "Parcial", "Неполный файл"), m["partial"])
		selection, _ := m["selection"].(map[string]any)
		add(t(
			"Selected cells with rows",
			"Celdas seleccionadas con registros",
			"Cel·les seleccionades amb registres",
			"Выбранные ячейки с записями",
		), selection["cells_with_rows"])
		add(pageRows, count("rows"))
		totals, _ := m["reported_totals"].(map[string]any)
		add(t("Reported trip weight", "Peso de los viajes publicados", "Pes dels viatges publicats", "Вес опубликованных поездок"), totals["expanded_trips"])
		add(t("Reported trip km", "Kilómetros de los viajes publicados", "Quilòmetres dels viatges publicats", "Километры опубликованных поездок"), totals["trip_km"])
		limit = t(
			"The departure time zone is unconfirmed.",
			"La zona horaria de salida sigue sin confirmarse.",
			"El fus horari de sortida continua sense confirmar.",
			"Часовой пояс отправления не подтверждён.",
		)
		if m["partial"] == true {
			limit += " " + t(
				"Only a sample is installed. District totals require the full file.",
				"Solo hay una muestra. Para calcular los totales por distrito hace falta el archivo completo.",
				"Només hi ha una mostra. Per calcular els totals per districte cal el fitxer complet.",
				"Установлена только выборка. Для итогов по районам нужен полный файл.",
			)
		}
	}
	if l != "" && limit != "" {
		answer += " " + limit
	}
	if slices.ContainsFunc([]string{"next_cursor", "next_offset"}, func(k string) bool { return m[k] != nil && m[k] != "" }) {
		answer += " " + t("More pages are available.", "Hay más páginas.", "Hi ha més pàgines.", "Есть ещё страницы.")
	}
	return answer, answer + "\n\n" + t(
		"Metric | Value",
		"Indicador | Valor",
		"Indicador | Valor",
		"Показатель | Значение",
	) + "\n--- | ---\n" + strings.Join(lines, "\n")
}
