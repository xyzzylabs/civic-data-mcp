package portals

import (
	"encoding/json"
	"strings"
	"time"
)

// Table identity follows TABLAS_OPERACION. Some INE operations (e.g.
// FRONTUR and EGATUR) share a COD prefix in DATOS_TABLA.
var ineTables = []nationalTable{
	{"24078", "IPC · Índice general de precios de consumo", "IPC"},
	{"14506", "EPA · Tasas de paro por edad y sexo", "EPA"},
	{"14508", "EPA · Tasas de empleo por edad y sexo", "EPA"},
	{"14509", "EPA · Tasas de actividad por edad y sexo", "EPA"},
	{"65285", "EPA · Población por edad y sexo", "EPA"},
	{"65293", "EPA · Activos por edad y sexo", "EPA"},
	{"65302", "EPA · Ocupados por edad y sexo", "EPA"},
	{"56940", "ECP · Población residente por fecha, sexo y edad", "ECP"},
	{"59013", "ECP · Inmigración del extranjero por trimestre y nacionalidad (3 principales países)", "ECP"},
	{"59018", "ECP · Emigración al extranjero por trimestre y nacionalidad (3 principales países)", "ECP"},
	{"60131", "ECP · Hogares en viviendas familiares por tamaño", "ECP"},
	{"60132", "ECP · Tamaño medio de los hogares en viviendas familiares", "ECP"},
	{"10823", "FRONTUR · Turistas por destino principal", "FREG"},
	{"10839", "EGATUR · Gasto de los turistas internacionales por destino principal", "FREG"},
	{"2074", "EOH · Viajeros y pernoctaciones en hoteles", "EOT"},
	{"2057", "IRSH · Ingresos por habitación disponible (RevPAR)", "EOT"},
	{"2059", "IRSH · Tarifa media diaria (ADR)", "EOT"},
	{"60272", "IPI · Producción industrial por destino económico de los bienes", "IPI"},
	{"79540", "IPV · Índices de precios de vivienda nueva y de segunda mano (media anual)", "IPV"},
	{"79563", "IPV · Índices de precios de vivienda nueva y de segunda mano (trimestrales)", "IPV"},
}

type ineSeries struct {
	COD, Nombre string
	Unidad      struct{ Nombre string }
	Escala      struct{ Factor string }
	MetaData    []struct {
		Id       int
		Codigo   string
		Variable struct{ Id int }
	}
	Data []struct {
		Fecha             string
		Anyo              int
		Periodo, TipoDato struct{ Nombre string }
		Valor             json.RawMessage
	}
}

// Verify the requested territorial dimension on every series. A name match
// could confuse a residence, destination or nationality with the region.
func (s ineSeries) catalonia() bool {
	found := false
	for _, m := range s.MetaData {
		if m.Variable.Id != 70 {
			continue
		}
		if found || m.Id != 9005 || m.Codigo != "09" {
			return false
		}
		found = true
	}
	return found
}

func ineRows(b []byte, t nationalTable, nult int) ([]map[string]any, error) {
	var series []ineSeries
	if json.Unmarshal(b, &series) != nil || len(series) == 0 {
		return nil, fail("schema_changed", "missing INE series")
	}
	if len(series) > 800 {
		return nil, fail("budget_exceeded", "INE window exceeds 800 series")
	}
	var rows []map[string]any
	seen := map[string]bool{}
	for _, s := range series {
		if !s.catalonia() || !strings.HasPrefix(s.COD, t.source) || seen[s.COD] || s.Nombre == "" || s.Unidad.Nombre == "" || s.Escala.Factor == "" || s.Data == nil || len(s.Data) > nult {
			return nil, fail("schema_changed", "unexpected INE region, series or observation count")
		}
		seen[s.COD] = true
		dates := map[string]bool{}
		for _, obs := range s.Data {
			at, err := time.Parse(time.RFC3339, obs.Fecha)
			date := at.Format(time.DateOnly)
			v, ok := publishedNumber(obs.Valor)
			if err != nil || !ok || at.Year() != obs.Anyo || dates[date] || obs.Periodo.Nombre == "" || obs.TipoDato.Nombre == "" {
				return nil, fail("schema_changed", "invalid or repeated INE observation")
			}
			dates[date] = true
			rows = append(rows, map[string]any{
				"ccaa": "09", "territory": "Catalunya", "series_id": s.COD, "series": strings.TrimSpace(s.Nombre),
				"date": date, "timestamp": obs.Fecha, "year": obs.Anyo, "period": obs.Periodo.Nombre,
				"value": v, "unit": s.Unidad.Nombre, "scale_factor": s.Escala.Factor, "status": obs.TipoDato.Nombre,
			})
		}
	}
	return rows, nil
}
