package osmtowers

import (
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"
)

type osmDocument struct {
	Nodes []osmNode `xml:"node"`
}

type osmNode struct {
	ID   int64    `xml:"id,attr"`
	Lat  string   `xml:"lat,attr"`
	Lon  string   `xml:"lon,attr"`
	Tags []osmTag `xml:"tag"`
}

type osmTag struct {
	Key   string `xml:"k,attr"`
	Value string `xml:"v,attr"`
}

// ParseOSM reads communication tower nodes from an OSM XML document. Ways are
// ignored because their geometry requires resolving referenced nodes; Overpass
// fetches already include a center for ways.
func ParseOSM(reader io.Reader) ([]Tower, error) {
	var document osmDocument
	if err := xml.NewDecoder(reader).Decode(&document); err != nil {
		return nil, fmt.Errorf("decode OSM XML: %w", err)
	}
	towers := make([]Tower, 0, len(document.Nodes))
	for _, node := range document.Nodes {
		tags := make(map[string]string, len(node.Tags))
		for _, tag := range node.Tags {
			tags[tag.Key] = tag.Value
		}
		if len(tags) == 0 || !isCommunicationTower(tags) {
			continue
		}
		lat, err := strconv.ParseFloat(strings.TrimSpace(node.Lat), 64)
		if err != nil {
			continue
		}
		lon, err := strconv.ParseFloat(strings.TrimSpace(node.Lon), 64)
		if err != nil {
			continue
		}
		if lat == 0 && lon == 0 {
			continue
		}
		towers = append(towers, Tower{
			OSMType:    "node",
			OSMID:      node.ID,
			Lat:        lat,
			Lon:        lon,
			Name:       firstTag(tags, "name"),
			HeightM:    parseHeight(firstTag(tags, "height")),
			Technology: firstTag(tags, "technology", "cell_technology"),
			Operator:   firstTag(tags, "operator"),
			ManMade:    firstTag(tags, "man_made"),
			TowerType:  firstTag(tags, "tower:type"),
			Mobile:     firstTag(tags, "communication:mobile_phone"),
			Source:     "openstreetmap",
		})
	}
	sortTowers(towers)
	return towers, nil
}
