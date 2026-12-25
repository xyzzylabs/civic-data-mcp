package service

import "github.com/xyzzylabs/civic-data-mcp/internal/weatherquery"

type Reanalysis = weatherquery.Reanalysis
type WeatherCoverage = weatherquery.WeatherCoverage
type StationCoverage = weatherquery.StationCoverage

func GetWeatherCoverage(root string, q Request) (WeatherCoverage, error) {
	return weatherquery.GetWeatherCoverage(root, weatherquery.Request(q))
}
