package wigle

import (
	"strings"
	"testing"
	"time"
)

func TestReadKML(t *testing.T) {
	payload := `<?xml version="1.0" encoding="UTF-8"?>
<kml xmlns="http://www.opengis.net/kml/2.2">
  <Document>
    <Folder>
      <name>Wifi Networks</name>
      <Placemark>
        <name>Cafe &amp; Friends</name>
        <description>Network ID: AA:BB:CC:DD:EE:01
Encryption: WPA2
Time: 2018-04-04T00:22:21.000-07:00
Signal: -78.0
Accuracy: 3.0
Type: WIFI
Frequency: 0</description>
        <styleUrl>#highConfidence</styleUrl>
        <Point><coordinates>13.42361355,52.5319252,0</coordinates></Point>
      </Placemark>
      <Folder>
        <Placemark>
          <name>Cell</name>
          <description>Network ID: 12345
Type: GSM
Time: 2018-04-04T00:22:21.000-07:00
Signal: -90.0</description>
          <Point><coordinates>13.4,52.5</coordinates></Point>
        </Placemark>
      </Folder>
      <Placemark>
        <name>Multi</name>
        <description>Network ID: AA:BB:CC:DD:EE:02
Encryption: None
Time: 2018-04-04T00:22:21.000-07:00
Signal: -55.0
Accuracy: 8.0
Type: WIFI
Frequency: 2412</description>
        <MultiGeometry><Point><coordinates>13.42,52.53</coordinates></Point></MultiGeometry>
      </Placemark>
      <Placemark>
        <name>No identifier</name>
        <description>Type: WIFI</description>
        <Point><coordinates>13.4,52.5</coordinates></Point>
      </Placemark>
    </Folder>
  </Document>
</kml>`

	observations, err := ReadKML(strings.NewReader(payload), "test.kml")
	if err != nil {
		t.Fatal(err)
	}
	if len(observations) != 3 {
		t.Fatalf("got %d observations, want 3: %+v", len(observations), observations)
	}
	wifi := observations[0]
	if wifi.SSID != "Cafe & Friends" {
		t.Fatalf("unexpected SSID: %q", wifi.SSID)
	}
	if wifi.BSSID != "aa:bb:cc:dd:ee:01" {
		t.Fatalf("unexpected BSSID: %q", wifi.BSSID)
	}
	if wifi.Latitude != 52.5319252 || wifi.Longitude != 13.42361355 {
		t.Fatalf("coordinates were swapped: %+v", wifi)
	}
	if wifi.Time.UTC().Format("2006-01-02T15:04:05Z") != "2018-04-04T07:22:21Z" {
		t.Fatalf("unexpected time: %s", wifi.Time)
	}
	if wifi.Confidence != "highconfidence" || wifi.AccuracyM != 3 {
		t.Fatalf("unexpected metadata: %+v", wifi)
	}
	if observations[1].Type != "GSM" || observations[1].BSSID != "12345" {
		t.Fatalf("unexpected non-WIFI placemark: %+v", observations[1])
	}
	if observations[2].BSSID != "aa:bb:cc:dd:ee:02" || observations[2].Frequency != 2412 {
		t.Fatalf("unexpected MultiGeometry placemark: %+v", observations[2])
	}
}

func TestValidKMLObservation(t *testing.T) {
	valid := KMLObservation{
		BSSID:     "aa:bb:cc:dd:ee:01",
		Type:      "WIFI",
		Latitude:  52.5,
		Longitude: 13.4,
		TimeRaw:   "2018-04-04T00:22:21.000-07:00",
	}
	parsed, err := time.Parse(time.RFC3339Nano, valid.TimeRaw)
	if err != nil {
		t.Fatal(err)
	}
	valid.Time = parsed
	if !validKMLObservation(valid) {
		t.Fatal("expected valid observation")
	}
	for name, observation := range map[string]KMLObservation{
		"cell":        {BSSID: valid.BSSID, Type: "GSM", Latitude: 52.5, Longitude: 13.4},
		"invalid mac": {BSSID: "nope", Type: "WIFI", Latitude: 52.5, Longitude: 13.4},
		"no time":     {BSSID: valid.BSSID, Type: "WIFI", Latitude: 52.5, Longitude: 13.4},
		"zero point":  {BSSID: valid.BSSID, Type: "WIFI", Latitude: 0, Longitude: 0, TimeRaw: "x"},
	} {
		if validKMLObservation(observation) {
			t.Fatalf("%s should be invalid: %+v", name, observation)
		}
	}
}
