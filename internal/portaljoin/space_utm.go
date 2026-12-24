package portaljoin

import "math"

// Invert ETRS89 / UTM 31N only. Krüger series through the fourth power
// of the third flattening, followed by iteration for geodetic latitude.
// https://proj.org/en/stable/operations/projections/tmerc.html and
// https://epsg.io/25831 accessed 2026-12-23. Positions use GRS 1980.
// No datum shift is applied when comparing these regional coordinates.
func spaceInverse(east, north float64) Point {
	const (
		f     = 1 / 298.257222101
		n     = f / (2 - f)
		scale = 0.9996 * 6378137 / (1 + n) * (1 + n*n/4 + n*n*n*n/64)
	)
	coeff := [...]float64{
		n * (-1.0/2 + n*(2.0/3+n*(-37.0/96+n/360))),
		n * n * (-1.0/48 + n*(-1.0/15+n*437/1440)),
		n * n * n * (-17.0/480 + n*37/840),
		-4397 * n * n * n * n / 161280,
	}
	xi, eta := north/scale, (east-500000)/scale
	u, v := xi, eta
	for i, b := range coeff {
		multiple := 2 * float64(i+1)
		u += b * math.Sin(multiple*xi) * math.Cosh(multiple*eta)
		v += b * math.Cos(multiple*xi) * math.Sinh(multiple*eta)
	}
	psi := math.Asinh(math.Sin(u) / math.Hypot(math.Sinh(v), math.Cos(u)))
	e := math.Sqrt(f * (2 - f))
	phi := math.Atan(math.Sinh(psi))
	for i := 0; i < 6; i++ {
		phi = math.Atan(math.Sinh(psi + e*math.Atanh(e*math.Sin(phi))))
	}
	return Point{Lat: phi * 180 / math.Pi, Lon: 3 + math.Atan2(math.Sinh(v), math.Cos(u))*180/math.Pi}
}
