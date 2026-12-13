package assets

import (
	_ "embed"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"wifimap/geo"
)

// CityAttribution is shown wherever the embedded city index is used.
const CityAttribution = "City data © GeoNames contributors (CC BY 4.0)"

type cityRecord struct {
	Name       string   `json:"n"`
	ASCII      string   `json:"a"`
	CountryCC  string   `json:"cc"`
	Country    string   `json:"c"`
	Latitude   float64  `json:"lat"`
	Longitude  float64  `json:"lon"`
	Alternates []string `json:"alt,omitempty"`
}

// City is one searchable European city or town.
type City struct {
	Name       string
	ASCII      string
	CountryCC  string
	Country    string
	Latitude   float64
	Longitude  float64
	Alternates []string

	search string
}

//go:embed cities-europe.json
var citiesJSON []byte

var (
	citiesOnce sync.Once
	citiesList []City
	citiesErr  error
)

// Cities returns the embedded European city index.
func Cities() ([]City, error) {
	citiesOnce.Do(func() {
		var records []cityRecord
		if err := json.Unmarshal(citiesJSON, &records); err != nil {
			citiesErr = err
			return
		}
		citiesList = make([]City, 0, len(records))
		for _, record := range records {
			city := City{
				Name:       record.Name,
				ASCII:      record.ASCII,
				CountryCC:  record.CountryCC,
				Country:    record.Country,
				Latitude:   record.Latitude,
				Longitude:  record.Longitude,
				Alternates: record.Alternates,
			}
			city.search = fold(city.Name + " " + city.ASCII + " " + strings.Join(city.Alternates, " ") + " " + city.Country + " " + city.CountryCC)
			citiesList = append(citiesList, city)
		}
	})
	return citiesList, citiesErr
}

// SearchCities returns up to limit cities matching query. Empty queries return
// the first cities alphabetically.
func SearchCities(query string, limit int) []City {
	cities, err := Cities()
	if err != nil {
		return nil
	}
	if limit <= 0 {
		limit = 25
	}
	foldedQuery := fold(query)
	tokens := strings.Fields(foldedQuery)
	type scored struct {
		city  City
		score int
	}
	var matches []scored
	for _, city := range cities {
		name := fold(city.Name)
		ascii := fold(city.ASCII)
		haystack := city.search

		score := 0
		if foldedQuery != "" {
			match := true
			for _, token := range tokens {
				if !strings.Contains(haystack, token) {
					match = false
					break
				}
			}
			if !match {
				continue
			}
			exactAlternate := false
			prefixAlternate := false
			for _, alternate := range city.Alternates {
				folded := fold(alternate)
				if folded == foldedQuery {
					exactAlternate = true
					break
				}
				if strings.HasPrefix(folded, foldedQuery) {
					prefixAlternate = true
				}
			}
			switch {
			case name == foldedQuery || ascii == foldedQuery:
				score = 6
			case exactAlternate:
				score = 5
			case strings.HasPrefix(name, foldedQuery) || strings.HasPrefix(ascii, foldedQuery):
				score = 3
			case prefixAlternate:
				score = 2
			case strings.Contains(name, foldedQuery) || strings.Contains(ascii, foldedQuery):
				score = 2
			default:
				score = 1
			}
		}
		matches = append(matches, scored{city: city, score: score})
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].city.Name < matches[j].city.Name
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	result := make([]City, 0, len(matches))
	for _, match := range matches {
		result = append(result, match.city)
	}
	return result
}

// FindCity returns the first city with an exact name match, falling back to an
// exact ASCII-name match.
func FindCity(name string) (City, bool) {
	cities, err := Cities()
	if err != nil {
		return City{}, false
	}
	folded := fold(name)
	for _, city := range cities {
		if fold(city.Name) == folded {
			return city, true
		}
	}
	for _, city := range cities {
		if fold(city.ASCII) == folded {
			return city, true
		}
	}
	return City{}, false
}

// CityDistance pairs a city with its distance from a coordinate.
type CityDistance struct {
	City      City
	DistanceM float64
}

// CitiesWithin returns all cities within radiusMeters of a coordinate, sorted
// by ascending distance. A radius <= 0 returns every city.
func CitiesWithin(lat, lon, radiusMeters float64) []CityDistance {
	cities, err := Cities()
	if err != nil {
		return nil
	}
	origin := geo.Point{Lat: lat, Lon: lon}
	var result []CityDistance
	for _, city := range cities {
		distance := geo.DistanceMeters(origin, geo.Point{Lat: city.Latitude, Lon: city.Longitude})
		if radiusMeters > 0 && distance > radiusMeters {
			continue
		}
		result = append(result, CityDistance{City: city, DistanceM: distance})
	}
	sort.SliceStable(result, func(i, j int) bool {
		if result[i].DistanceM != result[j].DistanceM {
			return result[i].DistanceM < result[j].DistanceM
		}
		return result[i].City.Name < result[j].City.Name
	})
	return result
}

// NearestCity returns the nearest city to a coordinate. Distance is in metres.
func NearestCity(lat, lon float64) (City, float64, bool) {
	cities := CitiesWithin(lat, lon, 0)
	if len(cities) == 0 {
		return City{}, math.Inf(1), false
	}
	return cities[0].City, cities[0].DistanceM, true
}

func fold(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = norm.NFD.String(value)
	var b strings.Builder
	for _, r := range value {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		b.WriteRune(r)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}
