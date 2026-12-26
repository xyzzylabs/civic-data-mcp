package indicators

import "strconv"

// These profiles are counts published by school, not individual records.
// Enrollment uses the published start year. For the other series the raw
// academic-year labels remain part of the exact key throughout comparison.
func educationSeries() []aggregateSeries {
	return []aggregateSeries{
		{
			id: "public_school_teachers", label: "Teaching staff in department-run public schools, excluding replacements",
			title: "personal docent en centres publics titularitat del departament d educacio",
			value: "total", keys: []string{"nom municipi", "curs", "codi centre", "total"},
			dimensions: map[string]string{"curs": "year", "codi centre": "school"},
			extras:     []string{"codi municipi 5", "codi municipi 6", "denominacio completa", "dones", "homes"},
			schoolYear: true,
		},
		{
			// The municipal school code is numeric and loses its leading
			// zero. Require exact school names rather than guessing the code.
			id: "subsidized_eso_students", label: "ESO students in publicly subsidized schools",
			title: "concerts educatius", value: "alumnes eso",
			keys:       []string{"municipi", "curs escolar", "nom centre", "alumnes eso"},
			dimensions: map[string]string{"curs escolar": "year", "nom centre": "school"},
			extras: []string{
				"alumnes einf", "alumnes pri", "codi centre", "despeses de funcionament", "dotacio plantilla",
				"nomina del personal del centre", "seg social", "titularitat", "unitats concertades einf",
				"unitats concertades eso", "unitats concertades pri",
			},
			schoolYear: true,
		},
		{
			// Program and level must both match. Additional breakdowns may
			// cause duplicate keys, which the selector rejects without summing.
			id: "school_enrollment", label: "Enrolled students by school, program and level",
			title: "alumnes matriculats per ensenyament i unitats dels centres docents",
			value: "matricules total", aliases: []string{"matr cules total"},
			keys:       []string{"nom municipi", "any", "codi centre", "codi ensenyament", "nivell", "matricules total"},
			dimensions: map[string]string{"any": "year", "codi centre": "school", "codi ensenyament": "program", "nivell": "level"},
			extras: []string{
				"codi comarca", "codi districte municipal", "codi estudis", "codi municipi 5", "codi municipi 6",
				"codi municip 6", "codi naturalesa", "codi titularitat", "codi area territorial", "codi delegaci",
				"coordenades geo x", "coordenades geo y", "coordenades utm x", "coordenades utm y",
				"curs", "denominacio completa", "denominaci completa", "georeferencia", "georefer ncia",
				"grau", "matricula concertada", "matr cula concertada", "matricules dones", "matricules homes",
				"matr cules dones", "matr cules homes", "modalitat", "nom comarca", "nom districte municipal",
				"nom dm", "nom ensenyament", "nom estudis", "nom naturalesa", "nom titularitat", "nom area territorial",
				"nom delegaci", "periode matricula", "per ode matr cula", "tematica", "tem tica", "unitats",
			},
		},
	}
}

// Only the period used to choose a target is reduced to its start year.
// Distinct original labels never become interchangeable observation keys.
func schoolStart(label string) (string, bool) {
	if len(label) != 9 || label[4] != '/' && label[4] != '-' ||
		!wholeCount.MatchString(label[:4]) || !wholeCount.MatchString(label[5:]) {
		return "", false
	}
	start, _ := strconv.Atoi(label[:4])
	end, _ := strconv.Atoi(label[5:])
	if start == 0 || end != start+1 {
		return "", false
	}
	return label[:4], true
}
