// Package geo provides the local distance metric shared by point queries.
package geo

import "math"

// Distance returns the equirectangular approximation in metres for nearby
// positions in decimal degrees. Longitudes must be on the same side of the
// date line. This is the historical metric used for radius comparisons.
func Distance(lat1, lon1, lat2, lon2 float64) float64 {
	const rad = math.Pi / 180
	x := (lon1 - lon2) * rad * math.Cos((lat1+lat2)*rad/2)
	return 6371000 * math.Hypot(x, (lat1-lat2)*rad)
}
