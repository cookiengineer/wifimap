package osmtowers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"wifimap/geo"
)

func TestFetchOverpass(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.Form.Get("data") == "" {
			t.Error("missing overpass query")
		}
		_, _ = w.Write([]byte(`{"elements":[{"type":"node","id":1,"lat":52.5300000,"lon":13.4250000,"tags":{"tower:type":"communication","height":"26"}}]}`))
	}))
	defer server.Close()

	bounds := geo.Bounds{
		Min: geo.Point{Lat: 52.52, Lon: 13.42},
		Max: geo.Point{Lat: 52.54, Lon: 13.43},
	}
	towers, err := FetchOverpass(context.Background(), bounds, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(towers) != 1 || towers[0].OSMID != 1 {
		t.Fatalf("unexpected towers: %+v", towers)
	}
}
