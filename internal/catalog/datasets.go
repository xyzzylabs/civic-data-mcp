package catalog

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

// PublisherFor binds native parsers to registered publisher identities.
// Optional display metadata must never change how a snapshot is verified.
func PublisherFor(id string) string {
	switch id {
	case FlowsID:
		return "MITMS"
	case "d7802fd1-cdfb-4562-9148-d18722d7e2d8", "25752522-3528-4c14-b68d-5f09a3e393bd", "462e7ea8-aa84-4892-b93f-3bc9ab8e5b4b", DailyID,
		EquipmentID, NoiseID, BicingStatusID, BicingInfoID,
		roadStateID, roadGeometryID, travelTimeID, gaugeSitesID,
		gaugeValuesID, districtsID, airID, electricityID,
		incidentsID, cultureID, sportsID, holidaysID,
		cityFestivalsID, festivalAttendanceID, merceID, grecID,
		auditoriumsID, ConcertsID:
		return publisher
	case PortID, passengersID, vesselsID:
		return PortPublisher
	case WeatherID, weatherStationsID, weatherVariablesID:
		return "Servei Meteorològic de Catalunya"
	case catalanAirID:
		return "Departament de Territori, Habitatge i Transició Ecològica"
	case regionalHolidaysID, localHolidaysID:
		return "Departament d'Empresa i Treball"
	case regionalCultureID:
		return "Agenda Cultural"
	case FixturesID:
		return "Fixture Download"
	}
	return ""
}
