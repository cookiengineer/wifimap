package assets

import (
	"encoding/json"
	"testing"
)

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
