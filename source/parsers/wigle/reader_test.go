package wigle

import (
	"strings"
	"testing"
	"time"
)

const csv16 = `WigleWifi-1.6,appRelease=test,model=test
MAC,SSID,AuthMode,FirstSeen,Channel,Frequency,RSSI,CurrentLatitude,CurrentLongitude,AltitudeMeters,AccuracyMeters,RCOIs,MfgrId,Type
1A:9F:EE:5C:71:C6,"Cafe, Guest","[WPA2-PSK-CCMP][ESS]",2018-08-01 13:08:27,161,5805,-67,52.5,13.4,34.2,3.2,5A03BA0000,,WIFI
`

func TestReaderV16(t *testing.T) {
	rows, format, err := ParseRows(csv16)
	if err != nil {
		t.Fatal(err)
	}
	if format.Version != "1.6" {
		t.Fatalf("version = %q", format.Version)
	}
	if len(rows) != 1 {
		t.Fatalf("got %d rows", len(rows))
	}
	row := rows[0]
	if row.MAC != "1a:9f:ee:5c:71:c6" {
		t.Fatalf("MAC = %q", row.MAC)
	}
	if row.SSID != "Cafe, Guest" {
		t.Fatalf("SSID = %q", row.SSID)
	}
	if row.Frequency == nil || *row.Frequency != 5805 || row.Channel == nil || *row.Channel != 161 {
		t.Fatalf("channel/frequency = %+v/%+v", row.Channel, row.Frequency)
	}
	if row.RSSI == nil || *row.RSSI != -67 {
		t.Fatalf("RSSI = %+v", row.RSSI)
	}
	if !row.TimeValid || !row.FirstSeen.Equal(time.Date(2018, 8, 1, 13, 8, 27, 0, time.UTC)) {
		t.Fatalf("FirstSeen = %v valid=%v", row.FirstSeen, row.TimeValid)
	}
	if row.RCOIs != "5A03BA0000" {
		t.Fatalf("RCOIs = %q", row.RCOIs)
	}
	if securityFromAuthMode(row.AuthMode) != "WPA2" {
		t.Fatalf("security = %q", securityFromAuthMode(row.AuthMode))
	}
}

func TestReaderV14DerivesFrequency(t *testing.T) {
	input := `MAC,SSID,AuthMode,FirstSeen,Channel,RSSI,CurrentLatitude,CurrentLongitude,AltitudeMeters,AccuracyMeters,Type
AA:BB:CC:DD:EE:FF,Home,[WPA2-PSK-CCMP][ESS],2020-01-02 03:04:05,6,-50,52.0,13.0,10,8,WIFI
`
	rows, format, err := ParseRows(input)
	if err != nil {
		t.Fatal(err)
	}
	if format.Version != "1.4" {
		t.Fatalf("version = %q", format.Version)
	}
	if len(rows) != 1 || rows[0].Frequency == nil || *rows[0].Frequency != 2437 {
		t.Fatalf("unexpected frequency: %+v", rows)
	}
}

func TestReaderMixedTypes(t *testing.T) {
	input := `WigleWifi-1.6,appRelease=test
MAC,SSID,AuthMode,FirstSeen,Channel,Frequency,RSSI,CurrentLatitude,CurrentLongitude,AltitudeMeters,AccuracyMeters,RCOIs,MfgrId,Type
AA:BB:CC:DD:EE:01,Wifi,[OPEN][ESS],2020-01-02 03:04:05,1,2412,-40,52.0,13.0,10,8,,,WIFI
12345,Cell,,2020-01-02 03:04:06,,,,52.0,13.0,10,8,,,LTE
`
	rows, _, err := ParseRows(input)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("got %d rows", len(rows))
	}
	if rows[1].Type != "LTE" || rows[1].MAC != "12345" {
		t.Fatalf("unexpected cell row: %+v", rows[1])
	}
}

func TestReaderInvalidCoordinates(t *testing.T) {
	input := `MAC,SSID,AuthMode,FirstSeen,Channel,RSSI,CurrentLatitude,CurrentLongitude,AltitudeMeters,AccuracyMeters,Type
AA:BB:CC:DD:EE:FF,Bad,,2020-01-02 03:04:05,1,-40,999,13.0,10,8,WIFI
`
	rows, _, err := ParseRows(input)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("got %d rows", len(rows))
	}
	if rows[0].Latitude != nil || rows[0].Longitude != nil {
		t.Fatalf("invalid coordinate was accepted: %+v", rows[0])
	}
	if len(rows[0].Warnings) == 0 {
		t.Fatal("expected warning")
	}
}

func TestWriterRoundTrip(t *testing.T) {
	rows, _, err := ParseRows(csv16)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := WriteCSV(&out, "1.6", map[string]string{"appRelease": "roundtrip"}, rows); err != nil {
		t.Fatal(err)
	}
	parsed, format, err := ParseRows(out.String())
	if err != nil {
		t.Fatal(err)
	}
	if format.Version != "1.6" || len(parsed) != 1 {
		t.Fatalf("unexpected round trip: %+v %+v", format, parsed)
	}
	if parsed[0].SSID != "Cafe, Guest" || parsed[0].MAC != "1a:9f:ee:5c:71:c6" {
		t.Fatalf("unexpected round trip row: %+v", parsed[0])
	}
}
