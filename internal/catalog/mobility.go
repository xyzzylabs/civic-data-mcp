package catalog

import (
	"cmp"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
)

const (
	RoadStateID   = roadStateID
	TravelTimeID  = travelTimeID
	GaugeValuesID = gaugeValuesID
	FlowsID       = "mitms-district-trips"
)

// Keep the four local vocabularies shared by search and query planning.
func init() {
	for lang, terms := range map[string][]string{"en": {"bikes", "bicycles"}, "es": {"bicis", "bicicletas"}, "ca": {"bicis", "bicicletes"}} {
		aliases[lang][BicingStatusID] = append(aliases[lang][BicingStatusID], terms...)
	}
	aliases["en"][WeatherID] = append(aliases["en"][WeatherID], "rain", "XEMA weather", "XEMA rainfall")
	aliases["en"][PortID] = append(aliases["en"][PortID], "rain", "Dispensari weather", "port rainfall")
	aliases["ru"] = map[string][]string{
		BicingStatusID: {"велосипеды", "велосипедов", "велосипеды bicing", "доступность велосипедов", "bicing", "велопрокат"},
		BicingInfoID:   {"станции bicing", "история станций", "расположение станций"},
		NoiseID:        {"шум", "шума", "уровень шума", "шумовое загрязнение"},
		EquipmentID:    {"датчики шума", "шумомеры"},
		WeatherID:      {"погода", "дождь", "xema", "погода xema", "осадки", "температура"},
		PortID:         {"погода", "дождь", "погода в порту", "dispensari", "осадки", "температура"},
		DailyID:        {"погода по дням"}, districtsID: {"районы", "границы районов"},
		weatherStationsID: {"метеостанции", "станции xema"}, weatherVariablesID: {"метеопараметры"},
		airID: {"качество воздуха", "загрязнение воздуха"}, catalanAirID: {"качество воздуха", "xvpca"},
		roadStateID:    {"пробки", "трафик", "дорожный трафик", "состояние дорог", "загруженность дорог"},
		roadGeometryID: {"геометрия дорог", "участки дорог"}, travelTimeID: {"время в пути", "время проезда"},
		gaugeSitesID:  {"расположение счётчиков", "расположение счетчиков"},
		gaugeValuesID: {"счётчики", "счетчики", "счётчики движения", "счетчики движения", "профили движения"},
		electricityID: {"электроэнергия"}, passengersID: {"пассажиры порта"}, vesselsID: {"суда"},
		incidentsID: {"происшествия"}, cultureID: {"культурные события"}, sportsID: {"спортивные события"},
		holidaysID: {"праздники"}, cityFestivalsID: {"фестивали"}, festivalAttendanceID: {"посещаемость фестивалей"},
		merceID: {"ла мерсе"}, grecID: {"грек"}, auditoriumsID: {"концертные залы"},
		regionalHolidaysID: {"праздники каталонии"}, localHolidaysID: {"местные праздники"},
		regionalCultureID: {"культура каталонии"}, ConcertsID: {"концерты"}, FixturesID: {"футбол"},
		"d7802fd1-cdfb-4562-9148-d18722d7e2d8": {"улицы"}, "25752522-3528-4c14-b68d-5f09a3e393bd": {"адреса"}, "462e7ea8-aa84-4892-b93f-3bc9ab8e5b4b": {"достопримечательности"},
	}
	for lang, terms := range map[string][]string{
		"en": {"district flows", "mobility flows", "district trips", "gauge profiles"},
		"es": {"flujos de movilidad", "viajes por distrito", "viajes entre distritos", "perfiles de aforo"},
		"ca": {"fluxos de mobilitat", "viatges per districte", "viatges entre districtes", "perfils d'aforament"},
		"ru": {"поездки между районами", "потоки мобильности", "поездки по районам", "профили счётчиков"},
	} {
		a := aliases[lang]
		a[FlowsID] = append([]string{"MITMS", "MITMA", FlowsID}, terms[:3]...)
		a[roadStateID] = append(a[roadStateID], "TRAMS")
		a[travelTimeID] = append(a[travelTimeID], "ITINERARIS")
		a[gaugeValuesID] = append(a[gaugeValuesID], terms[3])
	}
}

type Installed struct {
	Snapshot snapshot.Snapshot
	City     string
	Year     string
	Access   Access
}

func extend(groups []Match, q Request, query, p string, extra []Installed) []Match {
	for _, item := range extra {
		s := item.Snapshot
		m := s.Source
		if m.Input.Synthetic || q.City != "" && q.City != item.City || q.Year != "" && q.Year != item.Year {
			continue
		}
		if q.Month != "" && q.Month != m.DeclaredMonth && !(item.Access.Namespace == "gauges" && strings.HasPrefix(q.Month, item.Year+"-")) {
			continue
		}
		idx := slices.IndexFunc(datasets, func(d dataset) bool { return d.id == m.DatasetID })
		if idx < 0 {
			continue
		}
		d := datasets[idx]
		if !d.source.accepts(p) {
			continue
		}
		reason, alias := d.match(query, q.Language)
		if reason == "" {
			continue
		}
		i := slices.IndexFunc(groups, func(g Match) bool { return g.DatasetID == d.id && g.City == item.City && g.Publisher == m.Publisher })
		if i < 0 {
			i = len(groups)
			groups = append(groups, Match{DatasetID: d.id, City: item.City, OriginalName: d.name, OriginalTitle: d.title, Publisher: m.Publisher, MetadataURL: m.Input.Catalogue, MetadataAccessDate: m.AccessDate, MatchReason: reason, MatchedAlias: alias})
		}
		g := &groups[i]
		a := item.Access
		g.Editions = append(g.Editions, Edition{Access: &a, EditionYear: item.Year, Parser: m.Parser, Transform: m.Transform, SnapshotID: s.ID, Month: m.DeclaredMonth, DistributionID: m.DistributionID, File: m.Input.File, URL: m.Input.URL, Catalogue: m.Input.Catalogue, AccessDate: m.AccessDate, SHA256: m.Input.SHA256, ObservedFirstUTC: m.ObservedFirstUTC, ObservedLastUTC: m.ObservedLastUTC})
		g.EditionCount++
	}
	for _, g := range groups {
		slices.SortStableFunc(g.Editions, func(a, b Edition) int {
			return cmp.Or(cmp.Compare(b.EditionYear, a.EditionYear), cmp.Compare(b.Month, a.Month), cmp.Compare(a.SnapshotID, b.SnapshotID))
		})
	}
	return groups
}
