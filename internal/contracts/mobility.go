package contracts

import "github.com/google/jsonschema-go/jsonschema"

// Mobility binds offline mobility receipt replay to the full service's
// original request constraints for the same three readers.
func Mobility(name string, in *jsonschema.Schema) {
	if name == "read_mobility_flows" || name == "read_mobility_gauges" || name == "read_traffic" {
		zero := 0.0
		in.Properties["offset"].Minimum = &zero
		switch name {
		case "read_mobility_flows":
			in.Properties["origin"].Pattern = "^[0-9]{5,12}(_AM)?$"
			in.Properties["destination"].Pattern = in.Properties["origin"].Pattern
			in.Properties["periodo"].Pattern = "^([01][0-9]|2[0-3])$"
		case "read_traffic":
			in.Properties["road_clock"].Enum = []any{"Europe/Madrid"}
			in.Properties["id_tram"].Pattern = "^[0-9]{1,16}$"
		case "read_mobility_gauges":
			in.Properties["gauge_id"].Pattern = "^[A-Za-z0-9-]{1,48}$"
			in.Properties["gauge_type"].Enum = []any{"traffic", "bicycle", "ring_road"}
			in.Properties["day_type"].Enum = []any{"dilluns", "laborables", "divendres", "dissabte", "diumenge"}
			in.Properties["month"].Pattern = "^[0-9]{4}-(0[1-9]|1[0-2])$"
			for field, b := range map[string][2]float64{"lat": {41.3, 41.48}, "lon": {2.05, 2.25}, "radius_m": {1, 10000}, "offset": {0, 10000}} {
				in.Properties[field].Minimum, in.Properties[field].Maximum = &b[0], &b[1]
			}
		}
	}
}
