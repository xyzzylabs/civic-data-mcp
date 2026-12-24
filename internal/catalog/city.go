package catalog

import "strings"

// CitySlug accepts official accented names and the corresponding pack slug.
func CitySlug(s string) string {
	slug := strings.ReplaceAll(normalize(s), " ", "-")
	switch slug {
	case "gerona", "жирона", "херона", "жироне", "хероне", "жироны", "хероны":
		return "girona"
	case "lerida", "льейда", "льеида", "лерида", "льейде", "лериде", "льейды", "лериды":
		return "lleida"
	case "таррагона", "таррагоне", "таррагоны":
		return "tarragona"
	case "lhospitalet-de-llobregat", "l-hospitalet", "hospitalet-de-llobregat":
		return "l-hospitalet-de-llobregat"
	case "бадалона", "бадалоне", "бадалоны":
		return "badalona"
	case "матаро":
		return "mataro"
	case "сабадель", "сабаделе", "сабаделя":
		return "sabadell"
	case "террасса", "террассе", "террассы":
		return "terrassa"
	case "реус", "реусе", "реуса":
		return "reus"
	case "олот", "олоте", "олота":
		return "olot"
	case "вик", "вике", "вика":
		return "vic"
	case "гранольерс", "гранольерсе", "гранольерса":
		return "granollers"
	case "сан-кугат-дель-вальес", "сан-кугат", "сан-кугате":
		return "sant-cugat-del-valles"
	case "виланова-и-ла-желтру", "виланова-и-ла-гельтру":
		return "vilanova-i-la-geltru"
	case "оспиталет-де-льобрегат", "л-оспиталет-де-льобрегат", "оспиталет":
		return "l-hospitalet-de-llobregat"
	case "барселона", "барселоне", "барселоны":
		return "barcelona"
	}
	return slug
}
