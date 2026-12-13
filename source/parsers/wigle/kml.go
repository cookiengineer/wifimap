package wigle

import (
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

// KMLObservation is one WiGLE KML placemark.
type KMLObservation struct {
	SSID       string    `json:"ssid"`
	BSSID      string    `json:"bssid"`
	AuthMode   string    `json:"auth_mode,omitempty"`
	Type       string    `json:"type"`
	Time       time.Time `json:"time"`
	TimeRaw    string    `json:"time_raw,omitempty"`
	SignalDBM  float64   `json:"signal_dbm,omitempty"`
	AccuracyM  float64   `json:"accuracy_m,omitempty"`
	Latitude   float64   `json:"lat"`
	Longitude  float64   `json:"lon"`
	Altitude   float64   `json:"altitude_m,omitempty"`
	Frequency  int       `json:"frequency,omitempty"`
	Confidence string    `json:"confidence,omitempty"`
	SourceFile string    `json:"source_file,omitempty"`
}

type kmlPlacemark struct {
	Name        string `xml:"name"`
	Description string `xml:"description"`
	StyleURL    string `xml:"styleUrl"`
	Point       struct {
		Coordinates string `xml:"coordinates"`
	} `xml:"Point"`
	MultiGeometry struct {
		Point struct {
			Coordinates string `xml:"coordinates"`
		} `xml:"Point"`
	} `xml:"MultiGeometry"`
}

// ReadKML parses WiGLE KML from r. sourceFile is stored on every observation.
func ReadKML(r io.Reader, sourceFile string) ([]KMLObservation, error) {
	decoder := xml.NewDecoder(r)
	var result []KMLObservation
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("KML XML: %w", err)
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "Placemark" {
			continue
		}
		var placemark kmlPlacemark
		if err := decoder.DecodeElement(&placemark, &start); err != nil {
			return nil, fmt.Errorf("KML placemark: %w", err)
		}
		observation, ok, err := parseKMLPlacemark(placemark, sourceFile)
		if err != nil {
			return nil, err
		}
		if ok {
			result = append(result, observation)
		}
	}
	return result, nil
}

// ReadKMLFile parses a KML file.
func ReadKMLFile(path string) ([]KMLObservation, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return ReadKML(file, path)
}

func parseKMLPlacemark(placemark kmlPlacemark, sourceFile string) (KMLObservation, bool, error) {
	description := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(placemark.Description, "\r\n", "\n"), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		description[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	bssid := description["Network ID"]
	if bssid == "" {
		return KMLObservation{}, false, nil
	}
	coordinates := strings.TrimSpace(placemark.Point.Coordinates)
	if coordinates == "" {
		coordinates = strings.TrimSpace(placemark.MultiGeometry.Point.Coordinates)
	}
	if coordinates == "" {
		return KMLObservation{}, false, nil
	}
	parts := strings.Split(strings.Fields(coordinates)[0], ",")
	if len(parts) < 2 {
		return KMLObservation{}, false, nil
	}
	lon, err := strconv.ParseFloat(parts[0], 64)
	if err != nil {
		return KMLObservation{}, false, fmt.Errorf("KML longitude %q: %w", parts[0], err)
	}
	lat, err := strconv.ParseFloat(parts[1], 64)
	if err != nil {
		return KMLObservation{}, false, fmt.Errorf("KML latitude %q: %w", parts[1], err)
	}
	altitude := 0.0
	if len(parts) > 2 {
		altitude, _ = strconv.ParseFloat(parts[2], 64)
	}
	timeRaw := description["Time"]
	parsedTime, timeErr := time.Parse(time.RFC3339Nano, timeRaw)
	if timeErr != nil {
		return KMLObservation{}, false, fmt.Errorf("KML time %q: %w", timeRaw, timeErr)
	}
	signal, _ := strconv.ParseFloat(description["Signal"], 64)
	accuracy, _ := strconv.ParseFloat(description["Accuracy"], 64)
	frequency, _ := strconv.Atoi(description["Frequency"])
	return KMLObservation{
		SSID:       placemark.Name,
		BSSID:      strings.ToLower(bssid),
		AuthMode:   description["Encryption"],
		Type:       strings.ToUpper(description["Type"]),
		Time:       parsedTime.UTC(),
		TimeRaw:    timeRaw,
		SignalDBM:  signal,
		AccuracyM:  accuracy,
		Latitude:   lat,
		Longitude:  lon,
		Altitude:   altitude,
		Frequency:  frequency,
		Confidence: strings.TrimPrefix(strings.ToLower(placemark.StyleURL), "#"),
		SourceFile: sourceFile,
	}, true, nil
}
