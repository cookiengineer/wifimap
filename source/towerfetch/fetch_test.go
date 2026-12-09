package towerfetch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"wifimap/cache"
	"wifimap/geo"
)

func TestRunFetchesAndCachesTowers(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"elements":[{"type":"node","id":1,"lat":52.3840406,"lon":4.6394714,"tags":{"tower:type":"communication","technology":"UMTS","height":"26"}}]}`))
	}))
	defer server.Close()

	store := cache.New(t.TempDir())
	bounds := geo.Bounds{
		Min: geo.Point{Lat: 52.38, Lon: 4.63},
		Max: geo.Point{Lat: 52.39, Lon: 4.65},
	}
	result, err := Run(context.Background(), Options{
		Cache:    store,
		Area:     "haarlem-nl-15km",
		Bounds:   bounds,
		Endpoint: server.URL,
		Atlas:    "haarlem-nl-15km.pmtiles",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Count != 1 || result.Skipped {
		t.Fatalf("unexpected result: %+v", result)
	}
	towers, meta, err := store.LoadAreaTowers("haarlem-nl-15km")
	if err != nil {
		t.Fatal(err)
	}
	if len(towers) != 1 || meta.Atlas != "haarlem-nl-15km.pmtiles" {
		t.Fatalf("unexpected cache: %+v meta=%+v", towers, meta)
	}

	skipped, err := Run(context.Background(), Options{
		Cache:    store,
		Area:     "haarlem-nl-15km",
		Bounds:   bounds,
		Endpoint: server.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !skipped.Skipped || skipped.Count != 1 {
		t.Fatalf("expected skipped cache: %+v", skipped)
	}
}

func TestRunReturnsOverpassError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
	defer server.Close()

	store := cache.New(t.TempDir())
	_, err := Run(context.Background(), Options{
		Cache:    store,
		Area:     "haarlem-nl-15km",
		Bounds:   geo.Bounds{Min: geo.Point{Lat: 52.38, Lon: 4.63}, Max: geo.Point{Lat: 52.39, Lon: 4.65}},
		Endpoint: server.URL,
	})
	if err == nil {
		t.Fatal("expected an overpass error")
	}
}
