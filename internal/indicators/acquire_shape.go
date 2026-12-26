package indicators

import (
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// Infer a simple municipality-by-period series from the pinned field schema.
// Keep every key and quality field. Numeric-looking cells alone never establish
// a measure, a unit or permission to drop a possible dimension.
func inferredProjection(s *SemanticSource, measurement string, fields []portals.Field) (portals.ExpansionPage, string) {
	if s == nil || s.indexed == nil ||
		measurement == "consumption" || measurement == "reported_incidents" || measurement == "dwellings" || isWasteMeasure(measurement) {
		return portals.ExpansionPage{}, "unsupported_projection"
	}
	// Discovery may label a multi-format catalog as "ckan". Only the
	// replayed page's concrete adapter can establish a bounded read.
	mode := s.indexed.SampleMode
	if mode == "" {
		mode = s.indexed.Route
	}
	limit := 120
	switch mode {
	case "ods_records":
		limit = 100
	case "socrata", "ckan_datastore":
	default:
		return portals.ExpansionPage{}, "unsupported_projection"
	}
	ckan := mode == "ckan_datastore"
	names := map[string]bool{}
	byRole := map[string]string{}
	var flags []string
	title := catalog.Normalize(s.Title)
	for _, f := range fields {
		key := fieldKey(f.Name)
		if !clean(f.Name) || key == "" || names[key] {
			return portals.ExpansionPage{}, "ambiguous_field"
		}
		names[key] = true
		m := fieldSemantic(f.Name, f.Type)
		role := m.ID
		kind := catalog.Normalize(f.Type)
		number := quantityType(kind)
		text := kind == "text" || kind == "string" || kind == "varchar" || kind == "character varying"
		switch {
		case qualityField(f.Name):
			if !text && !number && kind != "boolean" && kind != "checkbox" {
				return portals.ExpansionPage{}, "unsupported_quality_field"
			}
			flags = append(flags, f.Name)
			continue
		case m.ID == "municipality":
			if !text || key == "addresses town" {
				return portals.ExpansionPage{}, "unverified_geography"
			}
		case m.ID == "municipality_code", m.ID == "year", m.ID == "month":
			if !text && !number || key == "codi municipi centre" {
				return portals.ExpansionPage{}, "unverified_key"
			}
		case m.Role == "measurement" && m.ID == measurement:
			if !number || m.Unit == "" {
				return portals.ExpansionPage{}, "unsupported_numeric_unit"
			}
			declared := fieldSemantic(f.Label, "")
			if declared.Role == "measurement" && (declared.ID != measurement || declared.Unit != "" && declared.Unit != m.Unit) {
				return portals.ExpansionPage{}, "conflicting_field_label"
			}
			role = "value"
		case ckan && f.Name == "_id" && number:
			// CKAN checks native order against raw records without projecting _id.
			continue
		case (m.ID == "county" || m.ID == "province") && text:
			continue
		case !ckan && number && m.Role == "measurement" && m.Unit != "":
			// Projected APIs omit the other published quantities from its response.
			continue
		case mode == "socrata" && reviewedCompanion(title, measurement, f.Name, number, text):
			continue
		default:
			return portals.ExpansionPage{}, "unreviewed_dimension"
		}
		if byRole[role] != "" {
			return portals.ExpansionPage{}, "ambiguous_field"
		}
		byRole[role] = f.Name
	}
	if byRole["municipality"] == "" || byRole["year"] == "" || byRole["value"] == "" {
		return portals.ExpansionPage{}, "missing_projection_field"
	}
	var columns []string
	for _, role := range []string{"municipality", "municipality_code", "year", "month", "value"} {
		if name := byRole[role]; name != "" {
			columns = append(columns, name)
		}
	}
	slices.Sort(flags)
	columns = append(columns, flags...)
	// Exercise the same admission checks used to compare saved pages, before
	// making any request. Exact filters and rows are verified after the read.
	v := sampleView{source: s, scope: byRole["municipality"], window: sampleWindow{Pages: []portals.Result{{Request: portals.Request{Columns: columns}}}}}
	plan, why := v.plan(measurement)
	if why != "" {
		return portals.ExpansionPage{}, why
	}
	if plan.input.Field != byRole["value"] {
		return portals.ExpansionPage{}, "measurement_not_projected"
	}
	return portals.ExpansionPage{Limit: limit, Columns: columns}, ""
}

func quantityType(kind string) bool {
	switch kind {
	case "number", "numeric", "decimal", "integer", "int", "int2", "int4", "int8", "smallint", "bigint", "double", "double precision", "float", "float4", "float8", "real":
		return true
	}
	return false
}

// These aggregate tables publish multiple statistics in parallel. Their
// additional quantity columns are not observation keys. Keep exceptions
// limited to the exact names and declared types in each reviewed family.
func reviewedCompanion(title, measurement, name string, number, text bool) bool {
	switch measurement {
	case "self_consumption", "power", "gross_production", "net_production":
		if !number || !hasPhrase(title, "produccio d energia electrica dades agregades") {
			return false
		}
		switch name {
		case "consums_bombament_kwh", "consums_propis_kwh", "distribuci_pr_pia_kwh", "energia_t_rmica_recuperada",
			"n_m_instal_lacions", "produccci_disponible_kwh", "vendes_a_la_xarxa_kwh":
			return true
		}
	case "sales_area":
		if !hasPhrase(title, "cens d establiments comercials de catalunya") {
			return false
		}
		if name == "mbit_territorial" {
			return text
		}
		switch name {
		case "altres", "automoci_i_carburants", "comer_mixt", "densitat_comercial_est_1", "densitat_comercial_m2_1_000",
			"equipament_llar", "equipament_persona", "establiments", "lleure_i_cultura", "percentatge_d_establiments",
			"percentatge_d_establiments_1", "percentatge_de_superf_cie", "percentatge_de_superf_cie_1", "poblaci",
			"quotidi_alimentari_exc_vending", "quotidi_no_alimentari", "sup_altres", "sup_automoci_i_carburants",
			"sup_comer_mixt", "sup_equipament_llar", "sup_equipament_persona", "sup_lleure_i_cultura",
			"sup_quotidi_alimentari_exc_vending", "sup_quotidi_no_alimentari", "superf_cie_mitjana_per":
			return number
		}
	}
	return false
}
