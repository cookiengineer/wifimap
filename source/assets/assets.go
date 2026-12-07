// Package assets contains embedded UI resources.
package assets

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

//go:embed protomaps-light.json
var protomapsLight []byte

// ProtomapsStyle returns the bundled Protomaps light style with the local tile
// URL and zoom range substituted.
func ProtomapsStyle(tileURL string, minZoom, maxZoom int) ([]byte, error) {
	var style map[string]any
	if err := json.Unmarshal(protomapsLight, &style); err != nil {
		return nil, err
	}
	sources, ok := style["sources"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("protomaps style: missing sources")
	}
	source, ok := sources["protomaps"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("protomaps style: missing protomaps source")
	}
	delete(source, "url")
	source["tiles"] = []string{tileURL}
	source["minzoom"] = minZoom
	source["maxzoom"] = maxZoom
	return json.Marshal(style)
}
