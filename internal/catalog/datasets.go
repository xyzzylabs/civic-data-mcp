package catalog

import "strings"

const (
	PortID         = "65312eb7-4435-4675-b2ac-854db48c44a1"
	PortPublisher  = "Autoritat Portuària de Barcelona"
	DailyID        = "cf1de5ca-9d1c-424c-9543-8ab23e7f478e"
	EquipmentID    = "cbecfbef-c925-4838-94ff-0c88e7a7b5f5"
	WeatherID      = "nzvn-apee"
	NoiseID        = "919d1ce6-6d42-4feb-b2db-3a68ff065b7c"
	BicingStatusID = "6aa3416d-ce1a-494d-861b-7bd07f069600"
	BicingInfoID   = "bd2462df-6e1e-4e37-8205-a4b8e7313b84"
	publisher      = "Ajuntament de Barcelona"

	roadStateID          = "8319c2b1-4c21-4962-9acd-6db4c5ff1148"
	roadGeometryID       = "1090983a-1c40-4609-8620-14ad49aae3ab"
	travelTimeID         = "1dffc2aa-882e-4765-bb98-9f77e1b21d4a"
	gaugeSitesID         = "2cdafd00-e37a-424e-a524-b551cd09052d"
	gaugeValuesID        = "a7a093f1-56ea-4766-a4ba-d6abad68d41d"
	districtsID          = "808daafa-d9ce-48c0-925a-fa5afdb1ed41"
	airID                = "0582a266-ea06-4cc5-a219-913b22484e40"
	electricityID        = "d9479057-781f-42b4-85e6-721bd0284130"
	incidentsID          = "8181e647-083e-48ec-b8a3-68b25b91ab83"
	cultureID            = "2767159c-1c98-46b8-a686-2b25b40cb053"
	sportsID             = "286de6ac-00db-47ae-9a8e-18c579cbfc2f"
	holidaysID           = "bef03e00-942b-443d-b2e6-d060f5b03cc3"
	cityFestivalsID      = "5a8ea22e-6e37-4867-99c0-ce2febe665b4"
	festivalAttendanceID = "d35087c8-e863-4b07-bb65-f08ee67d0af7"
	merceID              = "f3510ae4-5399-464e-9442-da24c11f3576"
	grecID               = "2af2db52-9069-4365-ac25-3f659d525d4a"
	auditoriumsID        = "5b3109b3-531a-4805-8f61-fcda32fca015"
	weatherStationsID    = "yqwd-vj5e"
	weatherVariablesID   = "4fb2-n3yi"
	catalanAirID         = "tasf-thgu"
	regionalHolidaysID   = "yf2b-mjr6"
	localHolidaysID      = "b4eh-r8up"
	regionalCultureID    = "rhpv-yr4f"
	passengersID         = "4165236c-3275-402e-9d98-593e36fb0ef6"
	vesselsID            = "5b8c4bdd-94c0-4273-83b0-bac1e2ee4334"

	// Local identifiers distinguish direct feeds from CKAN distributions.
	ConcertsID = "eicub-concerts"
	FixturesID = "fixture-laliga-barcelona"
)

type origin struct {
	publisher, template, accessed string
	aliases                       []string
}

func (o origin) accepts(filter string) bool {
	if filter == "" || normalize(o.publisher) == filter {
		return true
	}
	for _, a := range o.aliases {
		if normalize(a) == filter {
			return true
		}
	}
	return false
}

const (
	bcnTemplate    = "https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_show?id={id}"
	regionTemplate = "https://analisi.transparenciacatalunya.cat/d/{id}"
	catalogDate    = "2026-05-13"
	captureDate    = "2026-12-18"
)

var (
	bcnPlaces   = origin{publisher, bcnTemplate, "2026-12-23", []string{"Open Data BCN"}}
	bcn         = origin{publisher, bcnTemplate, catalogDate, []string{"Open Data BCN"}}
	port        = origin{PortPublisher, "https://opendata.portdebarcelona.cat/api/3/action/package_show?id={id}", catalogDate, []string{"Port de Barcelona"}}
	dispensari  = origin{PortPublisher, "https://opendata.portdebarcelona.cat/es/dataset/{id}", captureDate, port.aliases}
	meteo       = origin{"Servei Meteorològic de Catalunya", regionTemplate, captureDate, []string{"Meteocat", "Generalitat de Catalunya", "Dades Obertes Catalunya"}}
	environment = origin{"Departament de Territori, Habitatge i Transició Ecològica", regionTemplate, captureDate, []string{"Generalitat de Catalunya", "Dades Obertes Catalunya"}}
	labour      = origin{"Departament d'Empresa i Treball", regionTemplate, captureDate, environment.aliases}
	culture     = origin{"Agenda Cultural", regionTemplate, catalogDate, environment.aliases}
	concerts    = origin{publisher, "https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_show?id=ae47c8bb-d19e-43c0-8a7e-c1a78592f56c", catalogDate, []string{"EICUB", "Open Data BCN"}}
	fixtures    = origin{"Fixture Download", "https://fixturedownload.com/view/json/la-liga-2024/fc-barcelona", captureDate, []string{"FixtureDownload"}}
)

// See docs/search.md for metadata references, provider filters and feed IDs.
type dataset struct {
	id, name, title string
	source          origin
}

var datasets = []dataset{
	{FlowsID, FlowsID, "MITMS district origin-destination trips", origin{"MITMS", "https://movilidad-opendata.mitma.es/", "2026-12-24", []string{"MITMA"}}},
	{"d7802fd1-cdfb-4562-9148-d18722d7e2d8", "carrerer", "Barcelona street directory", bcnPlaces},
	{"25752522-3528-4c14-b68d-5f09a3e393bd", "llista-adreces-edificis", "Barcelona building addresses", bcnPlaces},
	{"462e7ea8-aa84-4892-b93f-3bc9ab8e5b4b", "punts-interes-turistic", "Barcelona points of interest", bcnPlaces},
	{PortID, "estacio-meteorolgica-dispensari-bosch-i-alsina", "Estación meteorológica Dispensari Bosch i Alsina", dispensari},
	{DailyID, "mesures-estacions-meteorologiques", "Statistical resources of the meteorological stations of the city of Barcelona", bcn},
	{EquipmentID, "xarxasoroll-equipsmonitor-instal", "Installations of the environmental noise monitoring network of the city of Barcelona", bcn},
	{WeatherID, WeatherID, "Dades meteorològiques de la XEMA", meteo},
	{NoiseID, "xarxasoroll-equipsmonitor-dades", "Data from the environmental noise monitoring network of the city of Barcelona", bcn},
	{BicingStatusID, "estat-estacions-bicing", "New Bicing stations status of Barcelona city", bcn},
	{BicingInfoID, "informacio-estacions-bicing", "New Bicing stations information of the city of Barcelona", bcn},
	{roadStateID, "trams", "Traffic state information by sections of the city of Barcelona", bcn},
	{roadGeometryID, "transit-relacio-trams", "Street sections relations of the public road of the city of Barcelona", bcn},
	{travelTimeID, "itineraris", "Traffic state information in the city of Barcelona by sections. Real time data, in relation to average time and 15 minute prediction.", bcn},
	{gaugeSitesID, "aforaments-descriptiu", "Mobility gauging equipment of the city of Barcelona", bcn},
	{gaugeValuesID, "aforaments-detall", "Mobility gauging detail of the city of Barcelona", bcn},
	{districtsID, "20170706-districtes-barris", "Administrative units of the city of Barcelona", bcn},
	{airID, "qualitat-aire-detall-bcn", "Air quality data from the measure stations of the city of Barcelona", bcn},
	{electricityID, "consum-electricitat-bcn", "Electricity consumption by postal code, economic sector and time interval in teh city of Barcelona", bcn},
	{incidentsID, "incidents-gestionats-gub", "Incidents managed for Guàrdia Urbana  in the city of Barcelona", bcn},
	{cultureID, "agenda-cultural", "Cultural Agenda in the city of Barcelona", bcn},
	{sportsID, "agenda-activitats-esportives", "Agenda of  sport activities of the city of Barcelona", bcn},
	{holidaysID, "calendari-festes-laborals", "City of Barcelona's public holidays calendar", bcn},
	{cityFestivalsID, "dades-festes-ciutat", "Data on city festivals in the city of Barcelona", bcn},
	{festivalAttendanceID, "dades-festivals", "Cultural festivals and fairs' attendance data in the city of Barcelona", bcn},
	{merceID, "dades-merce", "Attendance at La Mercè city festival in the city of Barcelona", bcn},
	{grecID, "dades-festival-grec", "Data on Grec Festival of Barcelona", bcn},
	{auditoriumsID, "dades-grans-auditoris", "Data from the big auditoriums of the city of Barcelona", bcn},
	{weatherStationsID, weatherStationsID, "Metadades estacions meteorològiques automàtiques", meteo},
	{weatherVariablesID, weatherVariablesID, "Metadades variables meteorològiques", meteo},
	{catalanAirID, catalanAirID, "Qualitat de l’aire als punts de mesurament automàtics de la Xarxa de Vigilància i Previsió de la Contaminació Atmosfèrica", environment},
	{regionalHolidaysID, regionalHolidaysID, "Calendari laboral de Catalunya", labour},
	{localHolidaysID, localHolidaysID, "Calendari de festes locals a Catalunya", labour},
	{regionalCultureID, regionalCultureID, "Agenda cultural de Catalunya (per localitzacions)", culture},
	{passengersID, "estadistiques-de-trfic-de-passatgers", "Estadístiques de tràfic de passatgers", port},
	{vesselsID, "estadistiques-de-trfic-de-vaixells", "Estadístiques de tràfic de vaixells", port},
	{ConcertsID, "recintes-gran-aforament", "Large capacity venues in the city of Barcelona", concerts},
	{FixturesID, "fc-barcelona", "FC Barcelona La Liga fixture", fixtures},
}

// PublisherFor returns the source identity used for discovery and receipts.
// An unknown ID has no default publisher.
func PublisherFor(id string) string {
	for _, d := range datasets {
		if d.id == id {
			return d.source.publisher
		}
	}
	return ""
}

func (d dataset) metadataURL() string { return strings.ReplaceAll(d.source.template, "{id}", d.id) }
