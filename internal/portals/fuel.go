package portals

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

const fuelURL = "https://energia.serviciosmin.gob.es/ServiciosRestCarburantes/PreciosCarburantes/EstacionesTerrestres/FiltroCCAA/09"

var fuelPrices = []Field{
	{"gasoline_95_e5", "number", "Precio Gasolina 95 E5"},
	{"gasoline_95_e5_premium", "number", "Precio Gasolina 95 E5 Premium"},
	{"gasoline_95_e10", "number", "Precio Gasolina 95 E10"},
	{"gasoline_95_e25", "number", "Precio Gasolina 95 E25"},
	{"gasoline_95_e85", "number", "Precio Gasolina 95 E85"},
	{"gasoline_98_e5", "number", "Precio Gasolina 98 E5"},
	{"gasoline_98_e10", "number", "Precio Gasolina 98 E10"},
	{"gasoline_renewable", "number", "Precio Gasolina Renovable"},
	{"diesel_a", "number", "Precio Gasoleo A"},
	{"diesel_b", "number", "Precio Gasoleo B"},
	{"diesel_premium", "number", "Precio Gasoleo Premium"},
	{"diesel_renewable", "number", "Precio Diésel Renovable"},
	{"biodiesel", "number", "Precio Biodiesel"},
	{"bioethanol", "number", "Precio Bioetanol"},
	{"cng", "number", "Precio Gas Natural Comprimido"},
	{"lng", "number", "Precio Gas Natural Licuado"},
	{"compressed_biogas", "number", "Precio Biogas Natural Comprimido"},
	{"liquefied_biogas", "number", "Precio Biogas Natural Licuado"},
	{"lpg", "number", "Precio Gases licuados del petróleo"},
	{"hydrogen", "number", "Precio Hidrogeno"},
	{"ammonia", "number", "Precio Amoniaco"},
	{"methanol", "number", "Precio Metanol"},
	{"adblue", "number", "Precio Adblue"},
}

// FuelDataset describes the public current-price feed. The ministry's
// municipality identifiers are distinct from INE municipality codes.
func FuelDataset() Dataset {
	d := Dataset{ID: "estaciones-terrestres", Title: "Precios de carburantes en estaciones de servicio · Catalunya",
		URL: fuelURL, Publisher: "Ministerio para la Transición Ecológica y el Reto Demográfico",
		Fields: []Field{
			{"station_id", "string", "IDEESS"},
			{"ccaa", "string", "IDCCAA"},
			{"province_code", "string", "IDProvincia"},
			{"province", "string", "Provincia"},
			{"miteco_municipality_id", "string", "IDMunicipio (MITECO)"},
			{"municipality", "string", "Municipio"},
			{"locality", "string", "Localidad"},
			{"postal_code", "string", "C.P."},
			{"address", "string", "Dirección"},
			{"brand", "string", "Rótulo"},
			{"hours", "string", "Horario"},
			{"sale_type", "string", "Tipo Venta"},
			{"latitude", "number", "Latitud (WGS84)"},
			{"longitude", "number", "Longitud (WGS84)"},
			{"date", "string", "Feed date (YYYY-MM-DD)"},
			{"timestamp", "string", "Feed timestamp without a time zone"},
		},
	}
	d.Fields = append(d.Fields, fuelPrices...)
	return d
}

func fuel(ctx context.Context, op string, q Request, fetch Fetch) (Result, error) {
	d := FuelDataset()
	if q.ResourceID != "" || op != "search" && q.DatasetID != d.ID {
		return Result{}, fail("invalid_request", "use estaciones-terrestres without a resource ID")
	}
	const note = "Current MITECO feed for Catalunya. The timestamp applies to the feed. Blank prices and missing coordinates are null. Filter by exact municipality name or MITECO municipality ID."
	if op != "query" {
		out := Result{Mode: "curated_catalog", Note: note, Total: count(1)}
		keywords := d.ID + " " + d.Title + " " + d.Publisher + " MITECO gasolineras gasolineres carburants fuel stations gasoline diesel Cataluña Catalonia"
		if op == "search" && !strings.Contains(catalog.Normalize(keywords), catalog.Normalize(q.Query)) {
			out.Total = count(0)
		} else if op == "describe" || q.Offset == 0 {
			out.Datasets = []Dataset{d}
		}
		return out, nil
	}
	if err := checkFields(d.Fields, q); err != nil {
		return Result{}, err
	}
	b, err := fetch(ctx, d.URL)
	if err != nil {
		return Result{}, err
	}
	rows, err := fuelRows(b)
	if err != nil {
		return Result{}, err
	}
	out, err := pageRows(rows, d.Fields, q)
	if err != nil {
		return Result{}, err
	}
	out.Mode = "miteco_stations"
	out.Note = note
	out.Datasets = []Dataset{d}
	return out, nil
}

var fuelDecimal = regexp.MustCompile("^[0-9]+(,[0-9]+)?$")

func fuelNumber(s string) (float64, bool) {
	if !fuelDecimal.MatchString(s) {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
	return v, err == nil
}

func fuelRows(b []byte) ([]map[string]any, error) {
	var doc struct {
		Fecha, ResultadoConsulta string
		ListaEESSPrecio          []map[string]string
	}
	bad := fail("schema_changed", "invalid MITECO region, station, date, coordinates or price")
	if !tabular.UniqueJSON(b) || json.Unmarshal(b, &doc) != nil || doc.ResultadoConsulta != "OK" || len(doc.ListaEESSPrecio) == 0 {
		return nil, bad
	}
	if len(doc.ListaEESSPrecio) > 5000 {
		return nil, fail("budget_exceeded", "MITECO feed exceeds 5000 stations")
	}
	at, err := time.Parse("02/01/2006 15:04:05", doc.Fecha)
	if err != nil {
		return nil, bad
	}
	date, stamp := at.Format(time.DateOnly), at.Format("2006-01-02T15:04:05")
	rows := make([]map[string]any, 0, len(doc.ListaEESSPrecio))
	seen := map[string]bool{}
	for _, s := range doc.ListaEESSPrecio {
		id := s["IDEESS"]
		if id == "" || seen[id] || s["IDCCAA"] != "09" || s["IDMunicipio"] == "" || s["Municipio"] == "" || s["IDProvincia"] == "" {
			return nil, bad
		}
		seen[id] = true
		row := map[string]any{
			"station_id": id, "ccaa": s["IDCCAA"], "province_code": s["IDProvincia"], "province": s["Provincia"],
			"miteco_municipality_id": s["IDMunicipio"], "municipality": s["Municipio"], "locality": s["Localidad"],
			"postal_code": s["C.P."], "address": s["Dirección"], "brand": s["Rótulo"], "hours": s["Horario"],
			"sale_type": s["Tipo Venta"], "date": date, "timestamp": stamp, "latitude": nil, "longitude": nil,
		}
		// Zero pairs occur in the live Barcelona feed. Keep the station
		// without assigning a point outside the autonomous community.
		a, hasLat := s["Latitud"]
		o, hasLon := s["Longitud (WGS84)"]
		if !hasLat || !hasLon {
			return nil, bad
		}
		if a != "" && o != "" {
			lat, validLat := fuelNumber(a)
			lon, validLon := fuelNumber(o)
			if !validLat || !validLon || lat > 90 || lon > 180 {
				return nil, bad
			}
			if lat != 0 && lon != 0 {
				row["latitude"], row["longitude"] = lat, lon
			}
		}
		for _, price := range fuelPrices {
			raw, exists := s[price.Label]
			if !exists {
				return nil, bad
			}
			row[price.Name] = nil
			if raw != "" {
				value, ok := fuelNumber(raw)
				if !ok {
					return nil, bad
				}
				row[price.Name] = value
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}
