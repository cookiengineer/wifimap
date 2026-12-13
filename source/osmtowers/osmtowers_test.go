package osmtowers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseOverpass(t *testing.T) {
	data := []byte(`{
	  "elements": [
	    {"type":"node","id":1001,"lat":52.5300000,"lon":13.4250000,"tags":{"man_made":"tower","tower:type":"communication","technology":"UMTS","height":"26"}},
	    {"type":"node","id":1002,"lat":52.5300060,"lon":13.4249824,"tags":{"man_made":"tower","tower:type":"communication","technology":"GSM 900","height":"28 m"}},
	    {"type":"way","id":7,"center":{"lat":52.5299878,"lon":13.4239358},"tags":{"man_made":"tower","tower:type":"communication","technology":"GSM 1800"}},
	    {"type":"node","id":9,"lat":52.6,"lon":13.5,"tags":{"man_made":"surveillance"}}
	  ]
	}`)
	towers, err := parseOverpass(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(towers) != 3 {
		t.Fatalf("got %d towers, want 3: %+v", len(towers), towers)
	}
	byID := map[int64]Tower{}
	for _, tower := range towers {
		byID[tower.OSMID] = tower
	}
	if byID[1001].HeightM != 26 || byID[1001].Technology != "UMTS" {
		t.Fatalf("unexpected node tower: %+v", byID[1001])
	}
	if byID[1002].HeightM != 28 {
		t.Fatalf("unexpected parsed height: %+v", byID[1002])
	}
	if byID[7].OSMType != "way" || byID[7].Lat != 52.5299878 {
		t.Fatalf("unexpected way tower: %+v", byID[7])
	}
}

func TestTowerFileRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "towers.jsonl")
	towers := []Tower{
		{OSMType: "node", OSMID: 2, Lat: 52.5, Lon: 13.4, Technology: "LTE"},
		{OSMType: "node", OSMID: 1, Lat: 52.4, Lon: 13.3, Technology: "UMTS"},
	}
	if err := WriteFile(path, towers); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 2 || loaded[0].OSMID != 1 || loaded[1].OSMID != 2 {
		t.Fatalf("unexpected towers: %+v", loaded)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestParseOSM(t *testing.T) {
	data := `<osm version="0.6">
  <node id="1" lat="52.5300000" lon="13.4250000">
    <tag k="man_made" v="tower"/>
    <tag k="tower:type" v="communication"/>
    <tag k="technology" v="UMTS"/>
    <tag k="height" v="26"/>
  </node>
  <node id="2" lat="52.6" lon="13.5">
    <tag k="man_made" v="surveillance"/>
  </node>
</osm>`
	towers, err := ParseOSM(strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(towers) != 1 || towers[0].OSMID != 1 || towers[0].HeightM != 26 {
		t.Fatalf("unexpected towers: %+v", towers)
	}
}
