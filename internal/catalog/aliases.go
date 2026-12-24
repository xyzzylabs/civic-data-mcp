package catalog

import (
	"strings"
	"unicode"
)

// A shared alias deliberately returns several candidates. Keep each language
// independent so an unknown phrase cannot silently match another dictionary.
var aliases = map[string]map[string][]string{
	"en": {
		"d7802fd1-cdfb-4562-9148-d18722d7e2d8": {"streets"},
		"25752522-3528-4c14-b68d-5f09a3e393bd": {"building addresses"},
		"462e7ea8-aa84-4892-b93f-3bc9ab8e5b4b": {"landmarks"},
		roadStateID:                            {"road traffic", "road states", "traffic states", "traffic", "traffic conditions", "road conditions", "traffic segments", "road segments"},
		roadGeometryID:                         {"road geometry", "traffic geometry", "road segment geometry", "road segments", "street sections", "street geometry", "road network"},
		travelTimeID:                           {"travel times", "travel time", "traffic", "road travel times", "route travel times", "traffic routes", "traffic itineraries", "itineraries"},
		gaugeSitesID:                           {"traffic counter locations", "mobility counter locations", "traffic counters", "mobility counters", "bicycle counters", "counter locations", "traffic gauges", "bike counters"},
		gaugeValuesID:                          {"traffic counts", "mobility counts", "traffic counters", "mobility counters", "bicycle counters", "bicycle counts", "traffic gauges", "bike counters", "counter readings"},
		districtsID:                            {"districts", "district boundaries", "district polygons", "administrative boundaries", "city boundaries"},
		airID:                                  {"municipal air quality", "air quality", "air pollution", "city air quality", "air quality stations"},
		electricityID:                          {"electricity consumption", "electricity", "power consumption", "electricity by postal code", "electricity usage"},
		incidentsID:                            {"municipal incidents", "incidents", "police incidents", "city police incidents", "urban guard incidents"},
		cultureID:                              {"city cultural events", "cultural agenda", "cultural events", "cultural calendar", "culture", "events"},
		sportsID:                               {"sports events", "sports agenda", "sports calendar", "sports activities", "sports", "events"},
		holidaysID:                             {"municipal holidays", "public holidays", "holidays", "holiday calendar", "city holidays", "bank holidays"},
		cityFestivalsID:                        {"city festivals", "city festivities", "festivals", "city celebrations", "local festivals"},
		festivalAttendanceID:                   {"festival attendance", "festivals", "festivals and fairs", "festival audiences", "fair attendance"},
		merceID:                                {"La Mercè", "Mercè", "La Mercè attendance", "Mercè festival"},
		grecID:                                 {"Grec Festival", "Grec", "Festival Grec", "Grec attendance"},
		auditoriumsID:                          {"auditoriums", "large auditoriums", "auditorium attendance", "concert halls"},
		weatherStationsID:                      {"weather stations", "weather station metadata", "weather station locations", "XEMA stations", "meteorological stations", "automatic weather stations"},
		weatherVariablesID:                     {"weather variables", "weather variable metadata", "XEMA variables", "meteorological variables", "weather variable codes"},
		catalanAirID:                           {"regional air quality", "air quality", "air pollution", "Catalonia air quality", "air quality stations", "XVPCA"},
		regionalHolidaysID:                     {"regional holidays", "public holidays", "holidays", "holiday calendar", "Catalonia holidays", "labour calendar"},
		localHolidaysID:                        {"local holidays", "public holidays", "holidays", "holiday calendar", "local holiday calendar"},
		regionalCultureID:                      {"Catalonia cultural events", "cultural agenda", "cultural events", "cultural calendar", "culture", "events", "cultural agenda by location"},
		passengersID:                           {"port passengers", "passenger traffic", "port passenger traffic", "cruise passengers", "port traffic"},
		vesselsID:                              {"port vessels", "vessel traffic", "ship traffic", "ships", "vessels", "port traffic"},
		ConcertsID:                             {"concert venues", "large concert venues", "concert attendance", "concerts", "concert audiences", "EICUB"},
		FixturesID:                             {"football results", "football matches", "football", "soccer results", "La Liga", "LaLiga", "FC Barcelona matches", "football fixtures"},
		PortID:                                 {"port weather", "dispensari", "hourly weather", "weather", "temperature", "precipitation", "rainfall"},
		DailyID:                                {"daily weather", "daily meteorological data", "weather"},
		EquipmentID:                            {"noise monitor locations", "noise monitor installations", "noise sensor locations"},
		WeatherID:                              {"weather", "hourly weather", "temperature", "precipitation", "rainfall", "XEMA"},
		NoiseID: {
			"noise", "noise levels", "noise monitoring", "environmental noise", "ambient noise",
			"noise monitors", "noise sensors", "sound levels", "LAeq",
		},
		BicingStatusID: {
			"bicing", "bike sharing", "bicing stations", "bike availability", "bicycle availability",
			"available bikes", "available bicycles", "bike station status", "station status", "bicing status",
			"bicing availability", "bicing station status", "bicing bike availability",
		},
		BicingInfoID: {
			"bicing", "bike sharing", "bicing stations", "station information", "station metadata",
			"station locations", "station location history", "bicing station locations",
			"bicing station history", "bicing station information", "bicing locations", "bike stations",
			"bicing station metadata", "bicing station location history", "station history",
			"bike station locations",
		},
	},
	"es": {
		"d7802fd1-cdfb-4562-9148-d18722d7e2d8": {"callejero"},
		"25752522-3528-4c14-b68d-5f09a3e393bd": {"direcciones"},
		"462e7ea8-aa84-4892-b93f-3bc9ab8e5b4b": {"puntos de interés"},
		roadStateID:                            {"estado del tráfico", "estados de tráfico", "tráfico", "tráfico por tramos", "estado del tránsito", "tramos de tráfico", "tráfico viario"},
		roadGeometryID:                         {"geometría de tramos", "geometría de calles", "tramos de tráfico", "tramos de calle", "red viaria", "relación de tramos"},
		travelTimeID:                           {"tiempos de viaje", "tiempo de viaje", "tráfico", "tiempo de recorrido", "tiempos de recorrido", "itinerarios", "itinerarios de tráfico"},
		gaugeSitesID:                           {"ubicación de aforos", "ubicaciones de aforos", "aforos", "aforos de movilidad", "aforos de tráfico", "contadores de bicicletas", "contadores de tráfico", "puntos de aforo"},
		gaugeValuesID:                          {"datos de aforo", "valores de aforo", "aforos", "aforos de movilidad", "aforos de tráfico", "contadores de bicicletas", "contadores de tráfico", "detalle de aforos"},
		districtsID:                            {"distritos", "límites de distritos", "límites de los distritos", "límites administrativos", "límites municipales"},
		airID:                                  {"calidad del aire municipal", "calidad del aire", "contaminación atmosférica", "contaminación del aire", "estaciones de calidad del aire"},
		electricityID:                          {"consumo eléctrico", "electricidad", "consumo de electricidad", "consumo eléctrico por código postal", "consumo de energía eléctrica"},
		incidentsID:                            {"incidencias municipales", "incidentes", "incidencias", "incidentes policiales", "incidentes de la guardia urbana", "guardia urbana"},
		cultureID:                              {"agenda cultural municipal", "agenda cultural", "eventos culturales", "calendario cultural", "cultura", "eventos"},
		sportsID:                               {"eventos deportivos", "agenda deportiva", "calendario deportivo", "actividades deportivas", "deportes", "eventos"},
		holidaysID:                             {"festivos municipales", "festivos", "días festivos", "calendario laboral", "calendario de festivos", "fiestas laborales"},
		cityFestivalsID:                        {"fiestas de la ciudad", "fiestas de ciudad", "festivales", "fiestas populares", "fiestas municipales"},
		festivalAttendanceID:                   {"asistencia a festivales", "festivales", "festivales y ferias", "público de festivales", "asistentes a festivales"},
		merceID:                                {"La Mercè", "Mercè", "asistencia a la Mercè", "fiestas de la Mercè"},
		grecID:                                 {"Festival Grec", "Grec", "asistencia al Grec"},
		auditoriumsID:                          {"auditorios", "grandes auditorios", "asistencia a auditorios", "salas de conciertos"},
		weatherStationsID:                      {"estaciones meteorológicas", "metadatos de estaciones meteorológicas", "ubicaciones de estaciones meteorológicas", "estaciones XEMA", "estaciones meteorológicas automáticas"},
		weatherVariablesID:                     {"variables meteorológicas", "metadatos de variables meteorológicas", "variables XEMA", "códigos de variables meteorológicas"},
		catalanAirID:                           {"calidad del aire regional", "calidad del aire", "contaminación atmosférica", "contaminación del aire", "estaciones de calidad del aire", "XVPCA"},
		regionalHolidaysID:                     {"festivos autonómicos", "festivos", "días festivos", "calendario laboral", "festivos de Cataluña", "calendario laboral de Cataluña"},
		localHolidaysID:                        {"festivos locales", "festivos", "días festivos", "fiestas locales", "calendario de fiestas locales"},
		regionalCultureID:                      {"agenda cultural de Cataluña", "agenda cultural", "eventos culturales", "calendario cultural", "cultura", "eventos", "agenda cultural por ubicación"},
		passengersID:                           {"pasajeros del puerto", "tráfico de pasajeros", "tráfico portuario de pasajeros", "pasajeros de cruceros", "tráfico portuario"},
		vesselsID:                              {"buques del puerto", "tráfico de buques", "tráfico de barcos", "barcos", "buques", "tráfico portuario"},
		ConcertsID:                             {"recintos de conciertos", "recintos de gran aforo", "asistencia a conciertos", "conciertos", "público de conciertos", "EICUB"},
		FixturesID:                             {"resultados de fútbol", "partidos de fútbol", "fútbol", "resultados de la liga", "La Liga", "LaLiga", "partidos del FC Barcelona"},
		PortID:                                 {"meteorología del puerto", "dispensari", "meteorología horaria", "meteorología", "temperatura", "precipitación", "lluvia"},
		DailyID:                                {"meteorología diaria", "datos meteorológicos diarios", "meteorología"},
		EquipmentID:                            {"ubicaciones de sensores de ruido", "instalaciones de ruido", "ubicaciones de sonómetros"},
		WeatherID:                              {"tiempo meteorológico", "meteorología horaria", "meteorología", "temperatura", "precipitación", "lluvia", "XEMA"},
		NoiseID: {
			"ruido", "niveles de ruido", "ruido ambiental", "contaminación acústica", "sensores de ruido",
			"monitorización del ruido", "LAeq",
			"Datos de la red de monitorización del ruido ambiental de la ciudad de Barcelona",
		},
		BicingStatusID: {
			"bicing", "bicicletas compartidas", "estaciones de bicing", "disponibilidad de bicicletas",
			"bicicletas disponibles", "disponibilidad de bicing", "disponibilidad de bicicletas de bicing",
			"estado de estaciones", "estado de las estaciones", "estado del bicing",
			"estado de las estaciones de bicing", "estado de estaciones de bicing",
			"estado de estaciones bicing", "disponibilidad de bicis", "bicis disponibles",
			"Estado de las estaciones del nuevo Bicing de la ciudad de Barcelona",
		},
		BicingInfoID: {
			"bicing", "bicicletas compartidas", "estaciones de bicing", "información de estaciones",
			"información de las estaciones", "ubicación de estaciones", "ubicación de las estaciones",
			"ubicación de las estaciones de bicing", "ubicación de estaciones de bicing",
			"historial de ubicaciones", "ubicaciones de bicing", "información de las estaciones de bicing",
			"información de estaciones de bicing", "información de estaciones bicing", "historial de estaciones",
			"Información de las estaciones del nuevo Bicing de la ciudad de Barcelona",
		},
	},
	"ca": {
		"d7802fd1-cdfb-4562-9148-d18722d7e2d8": {"carrers"},
		"25752522-3528-4c14-b68d-5f09a3e393bd": {"adreces"},
		"462e7ea8-aa84-4892-b93f-3bc9ab8e5b4b": {"punts d'interès"},
		roadStateID:                            {"estat del trànsit", "estats del trànsit", "trànsit", "trànsit per trams", "estat del trànsit per trams", "trams de trànsit"},
		roadGeometryID:                         {"geometria de trams", "geometria de carrers", "trams de trànsit", "trams de carrer", "xarxa viària", "relació de trams"},
		travelTimeID:                           {"temps de trajecte", "temps de viatge", "trànsit", "temps de recorregut", "itineraris de trànsit", "temps de desplaçament"},
		gaugeSitesID:                           {"ubicació dels aforaments", "ubicacions dels aforaments", "aforaments", "aforaments de mobilitat", "aforaments de trànsit", "comptadors de bicicletes", "comptadors de trànsit", "punts d'aforament"},
		gaugeValuesID:                          {"dades d'aforament", "valors d'aforament", "aforaments", "aforaments de mobilitat", "aforaments de trànsit", "comptadors de bicicletes", "comptadors de trànsit", "detall d'aforaments"},
		districtsID:                            {"districtes", "límits de districtes", "límits dels districtes", "límits administratius", "límits municipals"},
		airID:                                  {"qualitat de l'aire municipal", "qualitat de l'aire", "contaminació atmosfèrica", "contaminació de l'aire", "estacions de qualitat de l'aire"},
		electricityID:                          {"consum elèctric", "electricitat", "consum d'electricitat", "consum elèctric per codi postal", "consum d'energia elèctrica"},
		incidentsID:                            {"incidents municipals", "incidents", "incidències", "incidents policials", "incidents de la guàrdia urbana", "guàrdia urbana"},
		cultureID:                              {"agenda cultural municipal", "agenda cultural", "esdeveniments culturals", "calendari cultural", "cultura", "esdeveniments", "actes culturals"},
		sportsID:                               {"esdeveniments esportius", "agenda esportiva", "calendari esportiu", "activitats esportives", "esports", "esdeveniments", "actes esportius"},
		holidaysID:                             {"festius municipals", "festius", "dies festius", "calendari laboral", "calendari de festius", "festes laborals"},
		cityFestivalsID:                        {"festes de la ciutat", "festes de ciutat", "festivals", "festes populars", "festes municipals"},
		festivalAttendanceID:                   {"assistència a festivals", "festivals", "festivals i fires", "públic de festivals", "assistents a festivals"},
		merceID:                                {"La Mercè", "Mercè", "assistència a la Mercè", "festes de la Mercè"},
		grecID:                                 {"Festival Grec", "Grec", "assistència al Grec"},
		auditoriumsID:                          {"auditoris", "grans auditoris", "assistència a auditoris", "sales de concerts"},
		weatherStationsID:                      {"estacions meteorològiques", "metadades d'estacions meteorològiques", "ubicacions d'estacions meteorològiques", "estacions XEMA", "estacions meteorològiques automàtiques"},
		weatherVariablesID:                     {"variables meteorològiques", "metadades de variables meteorològiques", "variables XEMA", "codis de variables meteorològiques"},
		catalanAirID:                           {"qualitat de l'aire regional", "qualitat de l'aire", "contaminació atmosfèrica", "contaminació de l'aire", "estacions de qualitat de l'aire", "XVPCA"},
		regionalHolidaysID:                     {"festius autonòmics", "festius", "dies festius", "calendari laboral", "festius de Catalunya", "festes laborals de Catalunya"},
		localHolidaysID:                        {"festius locals", "festius", "dies festius", "festes locals", "calendari de festes locals"},
		regionalCultureID:                      {"agenda cultural de Catalunya", "agenda cultural", "esdeveniments culturals", "calendari cultural", "cultura", "esdeveniments", "actes culturals", "agenda cultural per ubicacions"},
		passengersID:                           {"passatgers del port", "tràfic de passatgers", "tràfic portuari de passatgers", "passatgers de creuers", "tràfic portuari"},
		vesselsID:                              {"vaixells del port", "tràfic de vaixells", "trànsit de vaixells", "vaixells", "tràfic portuari"},
		ConcertsID:                             {"recintes de concerts", "recintes de gran aforament", "assistència a concerts", "concerts", "públic de concerts", "EICUB"},
		FixturesID:                             {"resultats de futbol", "partits de futbol", "futbol", "resultats de la lliga", "La Liga", "LaLiga", "partits del FC Barcelona"},
		PortID:                                 {"meteorologia del port", "dispensari", "meteorologia horària", "meteorologia", "temperatura", "precipitació", "pluja"},
		DailyID:                                {"meteorologia diària", "dades meteorològiques diàries", "meteorologia"},
		EquipmentID:                            {"ubicacions de sensors de soroll", "instal·lacions de soroll", "ubicacions de sonòmetres"},
		WeatherID:                              {"temps meteorològic", "meteorologia horària", "meteorologia", "temperatura", "precipitació", "pluja", "XEMA"},
		NoiseID: {
			"soroll", "nivells de soroll", "soroll ambiental", "contaminació acústica", "sensors de soroll",
			"monitoratge del soroll", "LAeq",
			"Dades de la xarxa de monitoratge del soroll ambiental de la ciutat de Barcelona",
		},
		BicingStatusID: {
			"bicing", "bicicletes compartides", "estacions de bicing", "disponibilitat de bicicletes",
			"bicicletes disponibles", "disponibilitat de bicing", "disponibilitat de bicicletes de bicing",
			"estat de les estacions", "estat del bicing", "estat de les estacions de bicing",
			"estat de les estacions del bicing", "estat de les estacions del nou bicing",
		},
		BicingInfoID: {
			"bicing", "bicicletes compartides", "estacions de bicing", "informació de les estacions",
			"informació de les estacions de bicing", "ubicació de les estacions", "ubicació d'estacions",
			"ubicació de les estacions de bicing", "historial d'ubicacions", "ubicacions de bicing",
			"informació de les estacions del bicing", "informació de les estacions del nou bicing",
			"historial d'estacions",
		},
	},
}

// Fold the diacritics used by the pilot languages and treat punctuation as
// word breaks. Preserve source strings in the response.
func normalize(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch r {
		case 'à', 'á':
			r = 'a'
		case 'è', 'é':
			r = 'e'
		case 'í', 'ï':
			r = 'i'
		case 'ò', 'ó':
			r = 'o'
		case 'ú', 'ü':
			r = 'u'
		case 'ç':
			r = 'c'
		case 'ñ':
			r = 'n'
		}
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			r = ' '
		}
		b.WriteRune(r)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func (d dataset) match(q string, lang string) (reason, matched string) {
	switch q {
	case normalize(d.id):
		return "dataset_id", d.id
	case normalize(d.name):
		return "original_name", d.name
	case normalize(d.title):
		return "original_title", d.title
	}
	short := strings.TrimSuffix(strings.TrimPrefix(q, "barcelona "), " barcelona")
	for _, a := range aliases[lang][d.id] {
		if n := normalize(a); n == q || n == short {
			return "alias", a
		}
	}
	return "", ""
}
