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
		_, _ = w.Write([]byte(`{"elements":[{"type":"node","id":1,"lat":52.5300000,"lon":13.4250000,"tags":{"tower:type":"communication","technology":"UMTS","height":"26"}}]}`))
	}))
	defer server.Close()

	store := cache.New(t.TempDir())
	bounds := geo.Bounds{
		Min: geo.Point{Lat: 52.52, Lon: 13.42},
		Max: geo.Point{Lat: 52.54, Lon: 13.43},
	}
	result, err := Run(context.Background(), Options{
		Cache:    store,
		Area:     "berlin-de-15km",
		Bounds:   bounds,
		Endpoint: server.URL,
		Atlas:    "berlin-de-15km.pmtiles",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Count != 1 || result.Skipped {
		t.Fatalf("unexpected result: %+v", result)
	}
	towers, meta, err := store.LoadAreaTowers("berlin-de-15km")
	if err != nil {
		t.Fatal(err)
	}
	if len(towers) != 1 || meta.Atlas != "berlin-de-15km.pmtiles" {
		t.Fatalf("unexpected cache: %+v meta=%+v", towers, meta)
	}

	skipped, err := Run(context.Background(), Options{
		Cache:    store,
		Area:     "berlin-de-15km",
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
		Area:     "berlin-de-15km",
		Bounds:   geo.Bounds{Min: geo.Point{Lat: 52.52, Lon: 13.42}, Max: geo.Point{Lat: 52.54, Lon: 13.43}},
		Endpoint: server.URL,
	})
	if err == nil {
		t.Fatal("expected an overpass error")
	}
}
