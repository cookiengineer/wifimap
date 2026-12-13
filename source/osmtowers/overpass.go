package osmtowers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"wifimap/geo"
)

// FetchOverpass queries Overpass for communication towers in bounds.
func FetchOverpass(ctx context.Context, bounds geo.Bounds, endpoint string) ([]Tower, error) {
	if endpoint == "" {
		endpoint = DefaultOverpassURL
	}
	if !bounds.Min.Valid() || !bounds.Max.Valid() || bounds.Min.Lat >= bounds.Max.Lat || bounds.Min.Lon >= bounds.Max.Lon {
		return nil, fmt.Errorf("invalid tower bounds")
	}
	query := fmt.Sprintf(`[out:json][timeout:60];
(
  nwr["tower:type"="communication"](%s);
  nwr["man_made"="communications_tower"](%s);
  nwr["communication:mobile_phone"="yes"](%s);
);
out center tags;`,
		overpassBounds(bounds), overpassBounds(bounds), overpassBounds(bounds))

	form := url.Values{}
	form.Set("data", query)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("User-Agent", "wifimap/0.1 (offline atlas tower cache)")

	client := &http.Client{Timeout: 90 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return nil, fmt.Errorf("overpass returned %s: %s", response.Status, strings.TrimSpace(string(body)))
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 16*1024*1024))
	if err != nil {
		return nil, err
	}
	return parseOverpass(data)
}

type overpassResponse struct {
	Remark   string            `json:"remark"`
	Elements []overpassElement `json:"elements"`
}

type overpassElement struct {
	Type   string            `json:"type"`
	ID     int64             `json:"id"`
	Lat    float64           `json:"lat"`
	Lon    float64           `json:"lon"`
	Center *overpassCenter   `json:"center"`
	Tags   map[string]string `json:"tags"`
}

type overpassCenter struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

func parseOverpass(data []byte) ([]Tower, error) {
	var response overpassResponse
	if err := json.Unmarshal(data, &response); err != nil {
		return nil, fmt.Errorf("decode overpass response: %w", err)
	}
	if response.Remark != "" {
		lower := strings.ToLower(response.Remark)
		if strings.Contains(lower, "error") || strings.Contains(lower, "timeout") {
			return nil, fmt.Errorf("overpass: %s", response.Remark)
		}
	}
	towers := make([]Tower, 0, len(response.Elements))
	seen := map[string]bool{}
	for _, element := range response.Elements {
		if len(element.Tags) == 0 || !isCommunicationTower(element.Tags) {
			continue
		}
		lat, lon := element.Lat, element.Lon
		if element.Center != nil {
			lat, lon = element.Center.Lat, element.Center.Lon
		}
		if lat == 0 && lon == 0 {
			continue
		}
		key := fmt.Sprintf("%s/%d", element.Type, element.ID)
		if seen[key] {
			continue
		}
		seen[key] = true
		towers = append(towers, Tower{
			OSMType:    element.Type,
			OSMID:      element.ID,
			Lat:        lat,
			Lon:        lon,
			Name:       firstTag(element.Tags, "name"),
			HeightM:    parseHeight(firstTag(element.Tags, "height")),
			Technology: firstTag(element.Tags, "technology", "cell_technology"),
			Operator:   firstTag(element.Tags, "operator"),
			ManMade:    firstTag(element.Tags, "man_made"),
			TowerType:  firstTag(element.Tags, "tower:type"),
			Mobile:     firstTag(element.Tags, "communication:mobile_phone"),
			Source:     "openstreetmap",
		})
	}
	sortTowers(towers)
	return towers, nil
}

func overpassBounds(bounds geo.Bounds) string {
	return fmt.Sprintf("%.7f,%.7f,%.7f,%.7f", bounds.Min.Lat, bounds.Min.Lon, bounds.Max.Lat, bounds.Max.Lon)
}
