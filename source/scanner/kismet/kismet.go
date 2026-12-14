// Package kismet implements a Wi-Fi scan backend backed by the Kismet REST
// API.
package kismet

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"wifimap/model"
)

// Options configures the Kismet backend.
type Options struct {
	Address  string
	APIKey   string
	User     string
	Password string
	Timeout  time.Duration
}

// Backend polls Kismet for recently active devices.
type Backend struct {
	baseURL  string
	apiKey   string
	user     string
	password string
	client   *http.Client
	lastTime int64
	seen     map[string]int64
}

var fieldList = []string{
	"kismet.device.base.key",
	"kismet.device.base.macaddr",
	"kismet.device.base.name",
	"kismet.device.base.type",
	"kismet.device.base.phyname",
	"kismet.device.base.channel",
	"kismet.device.base.frequency",
	"kismet.device.base.first_time",
	"kismet.device.base.last_time",
	"kismet.device.base.crypt",
	"kismet.device.base.signal",
	"kismet.device.base.location",
	"kismet.device.base.cell",
	"dot11.device.last_bssid",
	"dot11.device.num_probed_ssids",
	"dot11.device.probed_ssid_map",
	"dot11.device.associated_client_map",
}

// New creates a Kismet backend.
func New(opts Options) *Backend {
	address := strings.TrimSpace(opts.Address)
	if address == "" {
		address = "http://127.0.0.1:2501"
	}
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	address = strings.TrimRight(address, "/")
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &Backend{
		baseURL:  address,
		apiKey:   opts.APIKey,
		user:     opts.User,
		password: opts.Password,
		client:   &http.Client{Timeout: timeout},
		seen:     map[string]int64{},
	}
}

func (b *Backend) Name() string { return model.OriginKismet }

func (b *Backend) Close() error { return nil }

func (b *Backend) Scan(ctx context.Context) ([]model.Observation, error) {
	result, err := b.ScanAll(ctx)
	if err != nil {
		return nil, err
	}
	return result.APs, nil
}

func (b *Backend) ScanAll(ctx context.Context) (model.ScanResult, error) {
	since := "-5"
	if b.lastTime > 0 {
		since = strconv.FormatInt(b.lastTime-1, 10)
	}
	url := b.baseURL + "/devices/last-time/" + since + "/devices.json"

	devices, err := b.fetch(ctx, url)
	if err != nil {
		return model.ScanResult{}, err
	}

	now := time.Now().Unix()
	var result model.ScanResult
	for _, device := range devices {
		flat := map[string]any{}
		flatten("", device, flat)

		key := getString(flat, "kismet.device.base.key")
		mac := strings.ToLower(getString(flat, "kismet.device.base.macaddr"))
		phyname := getString(flat, "kismet.device.base.phyname")
		typeName := getString(flat, "kismet.device.base.type")
		typeLower := strings.ToLower(typeName)
		phynameLower := strings.ToLower(phyname)

		cellType := cellTypeFromKismet(phyname, typeName)
		isWifi := phynameLower == "" ||
			strings.Contains(phynameLower, "802.11") ||
			strings.Contains(phynameLower, "wi-fi")
		if cellType != "" {
			cell, ok := b.cellObservation(flat, key, mac, typeName, phyname, cellType, now)
			if ok {
				result.Cells = append(result.Cells, cell)
				if last := int64(getNumber(flat, "kismet.device.base.last_time")); last > b.lastTime {
					b.lastTime = last
				}
			}
			continue
		}
		if !isWifi {
			continue
		}
		if mac == "" || !looksLikeMAC(mac) {
			continue
		}
		if key == "" {
			key = mac
		}
		if strings.Contains(typeLower, "client") && !strings.Contains(typeLower, "ap") {
			client, ok := b.clientObservation(flat, key, mac, typeName, now)
			if !ok {
				continue
			}
			result.Clients = append(result.Clients, client)
			if last := int64(getNumber(flat, "kismet.device.base.last_time")); last > b.lastTime {
				b.lastTime = last
			}
			continue
		}

		lastTime := int64(getNumber(flat, "kismet.device.base.last_time"))
		if lastTime == 0 {
			lastTime = now
		}
		if previous, ok := b.seen[key]; ok && lastTime <= previous {
			continue
		}
		b.seen[key] = lastTime
		if lastTime > b.lastTime {
			b.lastTime = lastTime
		}

		ssid := getString(flat, "kismet.device.base.name")
		if ssid == "" {
			ssid = getStringSuffix(flat, "kismet.device.base.dot11.ssid")
		}
		channel := int(getNumber(flat, "kismet.device.base.channel"))
		freq := int(getNumber(flat, "kismet.device.base.frequency"))
		if freq == 0 && channel > 0 {
			freq = frequencyFromChannel(channel)
		}
		if channel == 0 && freq > 0 {
			channel = channelFromFrequency(freq)
		}

		var rssi *int
		if value, ok := findNumberSuffix(flat, ".last_signal"); ok {
			valueInt := int(value)
			rssi = &valueInt
		}
		seenMS := (now - lastTime) * 1000
		if seenMS < 0 {
			seenMS = 0
		}

		obs := model.Observation{
			BSSID:        mac,
			SSID:         ssid,
			Security:     security(getString(flat, "kismet.device.base.crypt")),
			FrequencyMHz: freq,
			Channel:      channel,
			RSSIDBM:      rssi,
			Type:         "WIFI",
			SeenMS:       seenMS,
			ImportMeta: map[string]string{
				"kismet_key":       key,
				"kismet_type":      typeName,
				"kismet_last_time": strconv.FormatInt(lastTime, 10),
			},
		}
		result.APs = append(result.APs, obs)
	}

	sort.Slice(result.APs, func(i, j int) bool { return result.APs[i].BSSID < result.APs[j].BSSID })
	sort.Slice(result.Cells, func(i, j int) bool { return result.Cells[i].CellKey < result.Cells[j].CellKey })
	sort.Slice(result.Clients, func(i, j int) bool { return result.Clients[i].MAC < result.Clients[j].MAC })
	return result, nil
}

// clientObservation converts one Kismet client device into a wifimap client
// sighting. Kismet reports clients as normal devices with type "Wi-Fi Client"
// and exposes the last associated BSSID and probed SSIDs through dot11.device.
func (b *Backend) clientObservation(
	flat map[string]any,
	key string,
	mac string,
	typeName string,
	now int64,
) (model.ClientObservation, bool) {
	lastTime := int64(getNumber(flat, "kismet.device.base.last_time"))
	if lastTime == 0 {
		lastTime = now
	}
	if previous, ok := b.seen[key]; ok && lastTime <= previous {
		return model.ClientObservation{}, false
	}
	b.seen[key] = lastTime

	channel := int(getNumber(flat, "kismet.device.base.channel"))
	freq := int(getNumber(flat, "kismet.device.base.frequency"))
	if freq == 0 && channel > 0 {
		freq = frequencyFromChannel(channel)
	}
	if channel == 0 && freq > 0 {
		channel = channelFromFrequency(freq)
	}

	var rssi *int
	if value, ok := findNumberSuffix(flat, ".last_signal"); ok {
		valueInt := int(value)
		rssi = &valueInt
	}

	bssid := strings.ToLower(strings.TrimSpace(firstNonEmpty(
		getString(flat, "dot11.device.last_bssid"),
		getString(flat, "dot11.device.associated_bssid"),
		getStringSuffix(flat, ".dot11.device.last_bssid"),
		getStringSuffix(flat, "/dot11/device/last_bssid"),
	)))
	if !looksLikeMAC(bssid) {
		bssid = ""
	}

	probed := collectStringSuffix(flat,
		".dot11.probedssid.ssid",
		".probedssid.ssid",
		"/dot11/probedssid/ssid",
		".probedssid/ssid",
	)
	ssid := ""
	if len(probed) > 0 {
		ssid = probed[0]
	} else {
		name := strings.TrimSpace(getString(flat, "kismet.device.base.name"))
		if name != "" && !strings.EqualFold(name, "Wi-Fi Client") && !strings.EqualFold(name, typeName) {
			ssid = name
		}
	}

	seenMS := (now - lastTime) * 1000
	if seenMS < 0 {
		seenMS = 0
	}
	return model.ClientObservation{
		MAC:          mac,
		BSSID:        bssid,
		SSID:         ssid,
		ProbedSSIDs:  probed,
		Channel:      channel,
		FrequencyMHz: freq,
		RSSIDBM:      rssi,
		Randomized:   isLocallyAdministered(mac),
		SeenMS:       seenMS,
		Type:         "WIFI_CLIENT",
		ImportMeta: map[string]string{
			"kismet_key":       key,
			"kismet_type":      typeName,
			"kismet_last_time": strconv.FormatInt(lastTime, 10),
		},
	}, true
}

// collectStringSuffix finds all string values below keys that end with one of
// the supplied suffixes. Kismet's probed-SSID map is nested and its exact keys
// differ between versions, so suffix matching keeps the parser tolerant.
func collectStringSuffix(flat map[string]any, suffixes ...string) []string {
	seen := map[string]bool{}
	var result []string
	for key, value := range flat {
		matched := false
		for _, suffix := range suffixes {
			if strings.HasSuffix(key, suffix) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		text, ok := value.(string)
		if !ok {
			continue
		}
		text = strings.TrimSpace(text)
		if text == "" || seen[text] {
			continue
		}
		seen[text] = true
		result = append(result, text)
	}
	sort.Strings(result)
	return result
}

// isLocallyAdministered reports whether a MAC uses the locally administered
// bit. Android and modern client stacks use these addresses for MAC
// randomisation, so they are useful as a privacy hint but not a stable ID.
func isLocallyAdministered(mac string) bool {
	parts := strings.Split(mac, ":")
	if len(parts) < 1 || len(parts[0]) != 2 {
		return false
	}
	first, err := strconv.ParseUint(parts[0], 16, 8)
	if err != nil {
		return false
	}
	return first&0x02 != 0
}

func (b *Backend) cellObservation(
	flat map[string]any,
	key string,
	mac string,
	typeName string,
	phyname string,
	cellType string,
	now int64,
) (model.CellObservation, bool) {
	lastTime := int64(getNumber(flat, "kismet.device.base.last_time"))
	if lastTime == 0 {
		lastTime = now
	}
	if key == "" {
		key = mac
	}

	mcc := firstNonEmpty(
		getString(flat, "kismet.device.base.cell.mcc"),
		getString(flat, "kismet.device.base.cell.mcc_string"),
	)
	mnc := firstNonEmpty(
		getString(flat, "kismet.device.base.cell.mnc"),
		getString(flat, "kismet.device.base.cell.mnc_string"),
	)
	lac := int64(getNumber(flat, "kismet.device.base.cell.lac"))
	cid := int64(getNumber(flat, "kismet.device.base.cell.cid"))
	tac := int64(getNumber(flat, "kismet.device.base.cell.tac"))
	pci := int(getNumber(flat, "kismet.device.base.cell.pci"))
	arfcn := int(getNumber(flat, "kismet.device.base.cell.arfcn"))
	sid := int(getNumber(flat, "kismet.device.base.cell.sid"))
	nid := int(getNumber(flat, "kismet.device.base.cell.nid"))
	bid := int(getNumber(flat, "kismet.device.base.cell.bid"))
	if lac == 0 {
		lac = int64(getNumber(flat, "kismet.device.base.cell.tac"))
	}
	if key == "" {
		switch {
		case sid > 0 && nid > 0 && bid > 0:
			key = fmt.Sprintf("%d_%d_%d", sid, nid, bid)
		case mcc != "" && mnc != "" && (tac > 0 || lac > 0) && (cid > 0 || tac > 0):
			xac := lac
			if xac == 0 {
				xac = tac
			}
			key = fmt.Sprintf("%s%s_%d_%d", mcc, mnc, xac, cid)
		}
	}
	if key == "" {
		return model.CellObservation{}, false
	}
	if previous, ok := b.seen[key]; ok && lastTime <= previous {
		return model.CellObservation{}, false
	}

	var signal *int
	if value, ok := findNumberSuffix(flat, ".last_signal"); ok {
		valueInt := int(value)
		signal = &valueInt
	} else if value, ok := findNumberSuffix(flat, ".signal"); ok {
		valueInt := int(value)
		signal = &valueInt
	}
	seenMS := (now - lastTime) * 1000
	if seenMS < 0 {
		seenMS = 0
	}
	b.seen[key] = lastTime
	return model.CellObservation{
		Type:         cellType,
		CellKey:      key,
		NetworkName:  getString(flat, "kismet.device.base.name"),
		MCC:          mcc,
		MNC:          mnc,
		LAC:          lac,
		CID:          cid,
		TAC:          tac,
		PCI:          pci,
		ARFCN:        arfcn,
		SID:          sid,
		NID:          nid,
		BID:          bid,
		SignalDBM:    signal,
		SignalSource: strings.ToLower(cellType) + "_dbm",
		SeenMS:       seenMS,
	}, true
}

func cellTypeFromKismet(phyname, typeName string) string {
	combined := strings.ToUpper(strings.TrimSpace(phyname + " " + typeName))
	switch {
	case strings.Contains(combined, "LTE"):
		return "LTE"
	case strings.Contains(combined, "NR") || strings.Contains(combined, "5G"):
		return "NR"
	case strings.Contains(combined, "WCDMA") || strings.Contains(combined, "UMTS"):
		return "WCDMA"
	case strings.Contains(combined, "CDMA"):
		return "CDMA"
	case strings.Contains(combined, "GSM"):
		return "GSM"
	default:
		return ""
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func (b *Backend) fetch(ctx context.Context, url string) ([]map[string]any, error) {
	body, _ := json.Marshal(map[string]any{"fields": fieldList})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	b.authorize(req)

	resp, err := b.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("kismet request: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024*1024))
	if err != nil {
		return nil, fmt.Errorf("kismet read: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		// Some Kismet builds do not accept POST on this endpoint. Retry as GET
		// without field simplification.
		if resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusBadRequest {
			return b.fetchGET(ctx, url)
		}
		return nil, fmt.Errorf("kismet HTTP %d: %s", resp.StatusCode, truncate(string(data), 300))
	}
	return decodeDevices(data)
}

func (b *Backend) fetchGET(ctx context.Context, url string) ([]map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	b.authorize(req)
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("kismet request: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024*1024))
	if err != nil {
		return nil, fmt.Errorf("kismet read: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("kismet HTTP %d: %s", resp.StatusCode, truncate(string(data), 300))
	}
	return decodeDevices(data)
}

func (b *Backend) authorize(req *http.Request) {
	if b.apiKey != "" {
		req.Header.Set("KISMET", b.apiKey)
	}
	if b.user != "" || b.password != "" {
		req.SetBasicAuth(b.user, b.password)
	}
}

func decodeDevices(data []byte) ([]map[string]any, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, nil
	}
	if trimmed[0] == '[' {
		var devices []map[string]any
		if err := json.Unmarshal(trimmed, &devices); err != nil {
			return nil, fmt.Errorf("kismet JSON: %w", err)
		}
		return devices, nil
	}
	var wrapper struct {
		Devices []map[string]any `json:"devices"`
	}
	if err := json.Unmarshal(trimmed, &wrapper); err != nil {
		return nil, fmt.Errorf("kismet JSON: %w", err)
	}
	return wrapper.Devices, nil
}

func flatten(prefix string, value any, out map[string]any) {
	object, ok := value.(map[string]any)
	if !ok {
		if prefix != "" {
			out[prefix] = value
		}
		return
	}
	for key, child := range object {
		next := key
		if prefix != "" {
			next = prefix + "." + key
		}
		flatten(next, child, out)
	}
}

func get(flat map[string]any, key string) (any, bool) {
	if value, ok := flat[key]; ok {
		return value, true
	}
	// Also accept field-simplified keys that use slashes.
	if value, ok := flat[strings.ReplaceAll(key, ".", "/")]; ok {
		return value, true
	}
	return nil, false
}

func getString(flat map[string]any, key string) string {
	value, ok := get(flat, key)
	if !ok || value == nil {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return typed
	case json.Number:
		return typed.String()
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return fmt.Sprint(typed)
	}
}

func getStringSuffix(flat map[string]any, suffix string) string {
	for key := range flat {
		if strings.HasSuffix(key, suffix) {
			return getString(flat, key)
		}
	}
	return ""
}

func getNumber(flat map[string]any, key string) float64 {
	value, ok := get(flat, key)
	if !ok {
		return 0
	}
	return toNumber(value)
}

func findNumberSuffix(flat map[string]any, suffix string) (float64, bool) {
	for key, value := range flat {
		if strings.HasSuffix(key, suffix) {
			return toNumber(value), true
		}
	}
	return 0, false
}

func toNumber(value any) float64 {
	switch typed := value.(type) {
	case float64:
		return typed
	case float32:
		return float64(typed)
	case int:
		return float64(typed)
	case int64:
		return float64(typed)
	case json.Number:
		number, _ := typed.Float64()
		return number
	case string:
		number, _ := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		return number
	default:
		return 0
	}
}

func security(value string) string {
	upper := strings.ToUpper(value)
	switch {
	case strings.Contains(upper, "WPA3") || strings.Contains(upper, "SAE"):
		return "WPA3"
	case strings.Contains(upper, "WPA2") || strings.Contains(upper, "RSN"):
		return "WPA2"
	case strings.Contains(upper, "WPA"):
		return "WPA"
	case strings.Contains(upper, "WEP"):
		return "WEP"
	case upper == "" || strings.Contains(upper, "OPEN"):
		return "OPEN"
	default:
		return value
	}
}

func looksLikeMAC(value string) bool {
	if len(value) != 17 {
		return false
	}
	for i, c := range value {
		if i%3 == 2 {
			if c != ':' {
				return false
			}
			continue
		}
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func channelFromFrequency(freq int) int {
	switch {
	case freq == 2484:
		return 14
	case freq >= 2412 && freq <= 2472:
		return (freq - 2407) / 5
	case freq >= 5000 && freq < 5925:
		return (freq - 5000) / 5
	case freq >= 5955 && freq <= 7115:
		return (freq - 5950) / 5
	default:
		return 0
	}
}

func frequencyFromChannel(channel int) int {
	switch {
	case channel == 14:
		return 2484
	case channel >= 1 && channel <= 13:
		return 2407 + 5*channel
	case channel >= 32 && channel <= 177:
		return 5000 + 5*channel
	default:
		return 0
	}
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "..."
}
