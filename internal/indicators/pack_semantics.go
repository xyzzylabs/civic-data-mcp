package indicators

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
)

// packSemantics describes the native meaning of a release. Only nativeDefinitions
// and reviewed table mappings can authorize a numeric comparison. In particular,
// a metadata capture and an observation file may have the same dataset ID.
func packSemantics(p regions.Pack, s regions.Source) []Measure {
	if s.Input.File == "" {
		return packListing(p, s.DatasetID)
	}
	if s.Input.Synthetic {
		return nil
	}
	a := s.Adapter()
	var start time.Time
	if s.Month != "" {
		var err error
		start, _, err = snapshot.Month(s.Month, a.Zone)
		if err != nil {
			return nil
		}
	}
	m, err := a.Describe(s.Input, start)
	if err != nil || m.DatasetID != s.DatasetID || m.Input.URL != s.Input.URL {
		return nil
	}
	defs := nativeDefinitions(p, s)
	if len(defs) != 0 {
		out := make([]Measure, 0, len(defs))
		for _, d := range defs {
			out = append(out, Measure{
				ID: d.Indicator, Label: d.Label, Role: "measurement", Basis: "adapter",
				Field: d.SourceField, Unit: d.Unit, Grain: d.Grain, Method: d.Method,
				Universe: d.Universe, Quality: d.Quality,
			})
		}
		return out
	}
	if s.Profile != nil {
		return packProfile(s)
	}
	return readerMeasures(m)
}

// Only identify the district study in a known listing. Metadata has no
// observation date, quality sidecar or data digest of its own.
func packListing(p regions.Pack, id string) []Measure {
	for _, d := range p.Catalog {
		if d.ID != id {
			continue
		}
		if id == catalog.FlowsID && d.Publisher == "MITMS" && d.URL == "https://movilidad-opendata.mitma.es/" {
			return districtFlowMeasures("metadata")
		}
		return []Measure{{ID: "dataset_listing", Label: d.Title, Role: "record", Basis: "metadata",
			Grain: "dataset", Method: "Pack listing", Universe: "Catalog entries", Quality: "No pinned release in this pack."}}
	}
	return nil
}

func districtFlowMeasures(basis string) []Measure {
	m := Measure{ID: "district_trips", Label: "Expanded trips", Field: "viajes", Unit: "trip",
		Role: "measurement", Basis: basis, Grain: "departure_hour", Method: "MITMS basic district study",
		Universe: "Directed district pairs within the selected municipality",
		Quality:  "Aggregate estimates. Departure timezone unverified. Keep excluded and unreported cells distinct from zero."}
	km := m
	km.ID, km.Label, km.Field, km.Unit = "district_trip_km", "Expanded trip distance", "viajes_km", "trip-km"
	return []Measure{m, km}
}

// Keep pinned releases and independently installed snapshots aligned.
// A snapshot can describe an observed field without carrying a pack contract.
func nativeMeasures(m snapshot.Manifest) []Measure {
	if m.Input.Synthetic {
		return nil
	}
	if m.DatasetID == catalog.FlowsID && m.Parser == "mitms-basic-internal-od/v1" && m.Publisher == "MITMS" {
		return districtFlowMeasures("adapter")
	}
	if m.Profile != nil || m.DatasetID == catalog.WeatherID || m.DatasetID == catalog.PortID {
		p := regions.Pack{Timezone: m.Timezone}
		if m.Profile != nil {
			p.City = m.Profile.City
			p.Code = m.Profile.RequiredValues["codi_municipi"]
		}
		return packSemantics(p, regions.Source{DatasetID: m.DatasetID, Input: m.Input, Month: m.DeclaredMonth, Profile: m.Profile, Publisher: m.Publisher})
	}
	return readerMeasures(m)
}

// Native field annotations are keyed by the validated reader, not a title,
// language, source key or filename pattern. Keep unknown units empty.
func readerMeasures(m snapshot.Manifest) []Measure {
	r := nativeRules[m.Parser]
	switch m.DatasetID {
	case catalog.BicingStatusID:
		r = packRule{"station_update", "Bicing station status", "Reported stocks. Repeated updates do not measure trips.", []packField{
			{"bikes_available", "Bikes available", "num_bikes_available", "measurement", "count"},
			{"docks_available", "Docks available", "num_docks_available", "measurement", "count"},
			{"mechanical_bikes_available", "Mechanical bikes available", "num_bikes_available_types.mechanical", "measurement", "count"},
			{"electric_bikes_available", "Electric bikes available", "num_bikes_available_types.ebike", "measurement", "count"},
			{"station_status", "Station status", "status", "category", ""},
		}}
	case catalog.BicingInfoID:
		r = packRule{"station_update", "Bicing station information", "Reported position is valid at the observed update. Capacity and availability differ.", []packField{
			{"bike_station_location", "Station position", "lat,lon", "geometry", "degree"},
			{"bike_station_capacity", "Reported station capacity", "capacity", "measurement", "count"},
		}}
	case catalog.NoiseID:
		r = packRule{"minute", "One acoustic monitor", "Decibel scale inferred. Calibration unverified.", []packField{
			{"laeq_1min", "One-minute equivalent sound level", "Nivell_LAeq_1min", "measurement", "dB"},
		}}
		if m.Transform == snapshot.EnergyTransform {
			out := r.describe(m.Parser, "adapter")
			v := out[0]
			v.ID, v.Label, v.Grain, v.Method = "laeq_hour", "Hourly equivalent sound level", "hour", m.Transform
			v.Quality = "Energy mean of 60 complete minutes. Decibel scale inferred. Calibration unverified."
			return append(out, v)
		}
	}
	if r.quality == "" {
		r.quality = m.Measurement
	}
	// Legacy and current Bicing header layouts have the same transform.
	if m.DatasetID == catalog.BicingInfoID || m.DatasetID == catalog.BicingStatusID {
		return r.describe(m.Transform, "adapter")
	}
	return r.describe(m.Parser, "adapter")
}

type packField struct {
	id, label, name, role, unit string
}

type packRule struct {
	grain, universe, quality string
	fields                   []packField
}

func (r packRule) describe(method, basis string) []Measure {
	out := make([]Measure, 0, len(r.fields))
	for _, f := range r.fields {
		out = append(out, Measure{ID: f.id, Label: f.label, Field: f.name, Role: f.role, Unit: f.unit,
			Grain: r.grain, Method: method, Universe: r.universe, Quality: r.quality, Basis: basis})
	}
	return out
}

var nativeRules = map[string]packRule{
	"bcn-noise-equipment-csv/v1": {"installation", "Noise monitoring equipment", "", []packField{
		{"monitor_location", "Monitor position", "Latitud,Longitud", "geometry", "degree"},
		{"monitor_installation_dates", "Installation dates", "Data_Instalacio,Data_DesInstalacio", "time", ""},
	}},
	"bcn-meteocat-csv/v1": {"day", "Station date labels", "", []packField{
		{"daily_tm", "Reported TM", "VALOR (ACRÒNIM=TM)", "measurement", ""},
		{"daily_ppt", "Reported PPT", "VALOR (ACRÒNIM=PPT)", "measurement", ""},
	}},
	"bcn-address-csv/v1": {"address", "Building addresses", "", []packField{
		{"address_location", "Address point", "latitud_wgs84,longitud_wgs84", "geometry", "degree"},
		{"street_code", "Street code", "codi_carrer", "identifier", ""},
	}},
	"bcn-street-csv/v1": {"street", "Street names", "", []packField{
		{"street_id", "Street identifier", "codi_via", "identifier", ""},
		{"official_street_name", "Official street name", "nom_oficial", "dimension", ""},
	}},
	"bcn-landmark-csv/v1": {"listing", "Landmark directory", "", []packField{
		{"landmark_id", "Landmark identifier", "register_id", "identifier", ""},
		{"landmark_location", "Landmark point", "geo_epgs_4326_lat,geo_epgs_4326_lon", "geometry", "degree"},
	}},
	"native-districts/v1": {"district", "Municipal districts", "", []packField{
		{"district_boundary", "District polygon", "geometria_wgs84", "geometry", "degree"},
		{"district_code", "District code", "Codi_Districte", "identifier", ""},
	}},
	"native-road-map/v1": {"road_segment", "Road segment inventory", "", []packField{
		{"road_segment_path", "Segment polyline", "Coordenades", "geometry", "degree"},
		{"road_segment_id", "Segment identifier", "Tram", "identifier", ""},
	}},
	"native-traffic/v1": {"report", "TRAMS road segments", "Unzoned timestamp. Provisional legend maps 0 to no data, 1–5 to ordered levels and 6 to closure. Exclude forecasts.", []packField{
		{"traffic_state", "Current traffic state", "estatActual", "category", ""},
		{"road_segment_id", "Segment identifier", "idTram", "identifier", ""},
	}},
	"native-travel/v1": {"report", "ITINERARIS routes", "Only positive current seconds with infoDisponible=1. Unzoned timestamp. No verified TRAMS crosswalk. Exclude forecasts.", []packField{
		{"current_travel_time", "Current travel time", "tempsActual", "measurement", "s"},
		{"travel_available", "Current time available", "infoDisponible", "category", ""},
		{"itinerary_id", "Itinerary identifier", "idTram", "identifier", ""},
	}},
	"native-gauge-sites/v1": {"year", "Gauge inventory", "", []packField{
		{"gauge_location", "Gauge point", "Latitud,Longitud", "geometry", "degree"},
		{"gauge_type", "Gauge type", "Codi_tipus_aforament", "category", ""},
	}},
	"native-gauge-values/v1": {"month_day_type", "Gauge by source day type", "No hourly readings. Keep device classes separate. Averaging denominator unverified.", []packField{
		{"gauge_imd", "Published IMD", "Valor_IMD", "measurement", ""},
		{"gauge_day_type", "Day type", "Codi_tipus_dia", "category", ""},
	}},
	"native-city-air/v1": {"source_slot", "Station and pollutant by date", "", []packField{
		{"air_pollutant_slot", "Air pollutant value", "H01–H24", "measurement", ""},
		{"air_slot_flag", "Source slot flag", "V01–V24", "category", ""},
		{"air_pollutant_code", "Municipal pollutant code", "CODI_CONTAMINANT", "identifier", ""},
	}},
	"native-air-summary/v1": {"edition", "Regional air station and pollutant groups", "", []packField{
		{"air_report_count", "Reported row count", "rows_count", "measurement", "count"},
		{"air_pollutant", "Pollutant", "contaminant", "category", ""},
	}},
	"native-electricity/v1": {"day_band", "Postal code and economic sector", "Source unit unverified. Keep unknown bands separate. No hourly disaggregation.", []packField{
		{"electricity_consumption", "Electricity consumption", "Valor", "measurement", ""},
		{"electricity_band", "Time band", "Tram_Horari", "category", ""},
	}},
	"native-incidents/v1": {"month", "Municipal incidents by category and area", "", []packField{
		{"reported_incidents", "Reported incident count", "Numero_incidents_GUB", "measurement", "count"},
		{"incident_category", "Incident code", "Codi_Incident", "category", ""},
	}},
	"native-agenda/v1": {"listing", "Municipal agenda", "", []packField{
		{"agenda_listing", "Agenda entry", "register_id", "identifier", ""},
		{"listing_dates", "Listed start and end", "start_date,end_date", "time", ""},
	}},
	"native-culture/v1": {"listing", "Regional cultural agenda", "", []packField{
		{"culture_listing", "Cultural entry", "codi", "identifier", ""},
		{"listing_dates", "Listed start and end", "data_inici,data_fi", "time", ""},
	}},
	"native-concerts/v1": {"year", "Concert venue and indicator", "", []packField{
		{"concert_indicator", "Venue indicator", "Valor", "measurement", ""},
		{"concert_indicator_type", "Indicator type", "Indicador", "category", ""},
	}},
	"native-auditoriums/v1": {"year", "Auditorium and indicator", "", []packField{
		{"auditorium_indicator", "Auditorium indicator", "Valor", "measurement", ""},
		{"auditorium_indicator_type", "Indicator type", "Indicador", "category", ""},
	}},
	"native-grec/v1": {"year", "Grec genre and indicator", "", []packField{
		{"grec_indicator", "Genre indicator", "Valor", "measurement", ""},
		{"grec_indicator_type", "Indicator type", "Indicador", "category", ""},
	}},
	"native-merce/v1": {"year", "La Mercè activity", "", []packField{
		{"merce_attendance", "Reported attendance", "Assistents", "measurement", "count"},
	}},
	"native-festivities/v1": {"edition", "Municipal festivity records", "", []packField{
		{"festivity_attendance", "Reported attendance", "Assistents", "measurement", "count"},
	}},
	"native-festivals/v1": {"edition", "Festival records", "", []packField{
		{"festival_attendance_city", "Reported attendance in Barcelona", "Assistents_a_Barcelona", "measurement", "count"},
		{"festival_attendance_outside", "Reported attendance outside Barcelona", "Assistents_fora_de_Barcelona", "measurement", "count"},
	}},
	"native-league/v1": {"fixture", "League fixtures", "", []packField{
		{"home_score", "Reported home score", "HomeTeamScore", "measurement", "count"},
		{"away_score", "Reported away score", "AwayTeamScore", "measurement", "count"},
		{"fixture_time", "Published UTC timestamp", "DateUtc", "time", ""},
	}},
	"native-passengers/v1": {"month", "Port passenger categories", "Counts by source category. Repeated passengers are possible.", []packField{
		{"port_passengers", "Port passenger count", "MAN PAR Passatgers", "measurement", "count"},
	}},
	"native-vessels/v1": {"month", "Port vessel categories", "", []packField{
		{"vessel_calls", "Vessel calls", "ESC Escales", "measurement", "count"},
		{"gross_tonnage", "Gross tonnage", "ESC GT", "measurement", "GT"},
	}},
	"native-holidays/v1": {"listing", "Municipal holiday listings", "", []packField{
		{"holiday_dates", "Published date range", "DTSTART,DTEND", "time", ""},
	}},
	"native-local/v1": {"listing", "Local holiday listings", "", []packField{
		{"local_holiday_date", "Published date", "data", "time", ""},
		{"local_holiday_area", "Municipality code", "codi_municipi_ine", "identifier", ""},
	}},
	"native-region/v1": {"listing", "Regional holiday listings", "", []packField{
		{"regional_holiday_date", "Published date", "data", "time", ""},
	}},
	"native-stations/v1": {"station", "XEMA station directory", "Coordinates do not establish operating periods.", []packField{
		{"weather_station_id", "Station identifier", "codi_estacio", "identifier", ""},
		{"weather_station_location", "Station location", "latitud,longitud", "geometry", "degree"},
	}},
	"native-variables/v1": {"variable", "XEMA variable dictionary", "", []packField{
		{"weather_variable_id", "Variable code", "codi_variable", "identifier", ""},
		{"weather_variable_unit", "Declared source unit", "unitat", "dimension", ""},
	}},
	"native-ckan/v1": {"distribution", "CKAN distribution descriptors", "", []packField{
		{"distribution_id", "Resource identifier", "id", "identifier", ""},
		{"distribution_format", "Resource format", "format", "category", ""},
	}},
	"native-socrata/v1": {"column", "Socrata field descriptors", "", []packField{
		{"column_name", "Source field", "fieldName", "identifier", ""},
		{"column_type", "Declared data type", "dataTypeName", "category", ""},
	}},
}

// Operator mappings describe structure, even when their names resemble a
// built-in dataset. Restrict additional subject annotations to known endpoints.
func packProfile(s regions.Source) []Measure {
	p := s.Profile
	u, err := url.Parse(s.Input.URL)
	builtin := err == nil && u.Scheme == "https" && u.Host == "analisi.transparenciacatalunya.cat" &&
		u.User == nil && u.Fragment == "" && len(u.Query()["$select"]) == 1 &&
		u.Query().Get("$select") == strings.Join(p.Columns, ",") && !u.Query().Has("$group")
	if builtin && s.DatasetID == "pack:"+p.City+":air" && u.Path == "/resource/tasf-thgu.csv" && s.Input.Catalogue == "https://analisi.transparenciacatalunya.cat/d/tasf-thgu" && airColumns(p.Columns) {
		return packRule{"source_slot", "XVPCA station and pollutant by date", "Read the unit per pollutant row. Source slot clock and validity unverified. Empty slots are missing.", []packField{
			{"air_pollutant_slot", "Air pollutant value", "h01–h24", "measurement", ""},
			{"air_pollutant", "Pollutant", "contaminant", "category", ""},
			{"air_pollutant_unit", "Published row unit", "unitats", "dimension", ""},
			{"air_station_id", "Monitoring station", "codi_eoi", "identifier", ""},
		}}.describe("tasf-thgu", "profile")
	}
	if builtin &&
		s.DatasetID == "pack:"+p.City+":xema-stations" && u.Path == "/resource/yqwd-vj5e.json" && s.Input.Catalogue == "https://analisi.transparenciacatalunya.cat/d/yqwd-vj5e" &&
		slices.Contains(p.Columns, "codi_estacio") && p.Latitude == "latitud" && p.Longitude == "longitud" {
		return nativeRules["native-stations/v1"].describe("yqwd-vj5e", "profile")
	}
	fields := []packField{}
	for i, k := range p.KeyColumns {
		fields = append(fields, packField{fmt.Sprintf("profile_key_%d", i+1), "Source key component", k, "identifier", ""})
	}
	if p.Date != "" {
		fields = append(fields, packField{"profile_date", "Source date label", p.Date, "time", ""})
	}
	if p.Latitude != "" {
		fields = append(fields, packField{"profile_location", "Source position", p.Latitude + "," + p.Longitude, "geometry", "degree"})
	}
	if len(fields) == 0 && len(p.Columns) > 0 {
		fields = append(fields, packField{"profile_row", "Source record", p.Columns[0], "record", ""})
	}
	return packRule{"record", "Selected source records", "Profile structure only. Measurement semantics unverified.", fields}.describe("declared columns", "profile")
}

func airColumns(cols []string) bool {
	fields := []string{"codi_eoi", "unitats", "contaminant", "data"}
	for i := 1; i <= 24; i++ {
		fields = append(fields, fmt.Sprintf("h%02d", i))
	}
	for _, field := range fields {
		if !slices.Contains(cols, field) {
			return false
		}
	}
	return true
}
