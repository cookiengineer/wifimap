package assets

import (
	"encoding/json"
	"testing"
)

func TestSearchCities(t *testing.T) {
	results := SearchCities("Amsterdam", 5)
	if len(results) == 0 || results[0].Name != "Amsterdam" {
		t.Fatalf("unexpected Amsterdam results: %+v", results)
	}
	results = SearchCities("munchen", 5)
	if len(results) == 0 {
		t.Fatal("expected Munich result")
	}
	found := false
	for _, city := range results {
		if city.Name == "Munich" || city.ASCII == "Munchen" || city.Name == "München" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected Munich in results: %+v", results)
	}
	results = SearchCities("Netherlands", 5)
	if len(results) == 0 {
		t.Fatal("expected country search results")
	}
}

func TestCitiesWithin(t *testing.T) {
	// Prenzlauer Berg, Berlin.
	cities := CitiesWithin(52.5343, 13.4219, 5000)
	if len(cities) == 0 {
		t.Fatal("expected cities near Prenzlauer Berg")
	}
	foundBerlin := false
	foundPrenzlauerBerg := false
	for _, entry := range cities {
		switch entry.City.Name {
		case "Berlin":
			foundBerlin = true
			if entry.DistanceM > 5000 {
				t.Fatalf("Berlin too far: %.0f m", entry.DistanceM)
			}
		case "Prenzlauer Berg":
			foundPrenzlauerBerg = true
		}
	}
	if !foundBerlin || !foundPrenzlauerBerg {
		t.Fatalf("missing Berlin/Prenzlauer Berg: %+v", cities)
	}

	// Hockenheim, not Speyer.
	city, distance, ok := NearestCity(49.3146, 8.5535)
	if !ok || city.Name != "Hockenheim" || distance > 3000 {
		t.Fatalf("expected Hockenheim, got %+v (%.0f m)", city, distance)
	}

	found, ok := FindCity("hockenheim")
	if !ok || found.Name != "Hockenheim" {
		t.Fatalf("FindCity(hockenheim) = %+v, %v", found, ok)
	}
}

func TestProtomapsStyle(t *testing.T) {
	data, err := ProtomapsStyle("http://127.0.0.1:1234/berlin/{z}/{x}/{y}.mvt", 3, 15)
	if err != nil {
		t.Fatal(err)
	}
	var style map[string]any
	if err := json.Unmarshal(data, &style); err != nil {
		t.Fatal(err)
	}
	source := style["sources"].(map[string]any)["protomaps"].(map[string]any)
	tiles := source["tiles"].([]any)
	if tiles[0] != "http://127.0.0.1:1234/berlin/{z}/{x}/{y}.mvt" {
		t.Fatalf("unexpected tiles: %#v", tiles)
	}
	if source["minzoom"].(float64) != 3 || source["maxzoom"].(float64) != 15 {
		t.Fatalf("unexpected zoom: %#v", source)
	}
	if _, ok := style["layers"].([]any); !ok {
		t.Fatal("missing layers")
	}
}
