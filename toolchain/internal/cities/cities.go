// Package cities generates wifimap's embedded European city index from the
// GeoNames cities5000 dump.
//
// It replaces the former tools/gen-cities.py helper so that maintainers no
// longer need a Python installation.
package cities

import (
	"archive/zip"
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// DefaultURL is the GeoNames cities5000 archive.
	DefaultURL = "https://download.geonames.org/export/dump/cities5000.zip"
	// DefaultOutput is the committed city index, relative to the repo root.
	DefaultOutput = "source/assets/cities-europe.json"
	// ArchiveEntry is the file read from the GeoNames zip archive.
	ArchiveEntry = "cities5000.txt"
	// AlternateMinPopulation is the population from which alternate names are
	// included in the index.
	AlternateMinPopulation = 10000
	// maxAlternateLength is the longest alternate name (in runes) to keep.
	maxAlternateLength = 80
)

// Countries maps GeoNames country codes to display names. Only these
// countries are included in the index.
var Countries = map[string]string{
	"AD": "Andorra", "AL": "Albania", "AT": "Austria",
	"BA": "Bosnia and Herzegovina", "BE": "Belgium", "BG": "Bulgaria",
	"BY": "Belarus", "CH": "Switzerland", "CY": "Cyprus",
	"CZ": "Czechia", "DE": "Germany", "DK": "Denmark", "EE": "Estonia",
	"ES": "Spain", "FI": "Finland", "FO": "Faroe Islands", "FR": "France",
	"GB": "United Kingdom", "GG": "Guernsey", "GI": "Gibraltar",
	"GR": "Greece", "HR": "Croatia", "HU": "Hungary", "IE": "Ireland",
	"IM": "Isle of Man", "IS": "Iceland", "IT": "Italy", "JE": "Jersey",
	"LI": "Liechtenstein", "LT": "Lithuania", "LU": "Luxembourg",
	"LV": "Latvia", "MC": "Monaco", "MD": "Moldova", "ME": "Montenegro",
	"MK": "North Macedonia", "MT": "Malta", "NL": "Netherlands",
	"NO": "Norway", "PL": "Poland", "PT": "Portugal", "RO": "Romania",
	"RS": "Serbia", "RU": "Russia", "SE": "Sweden", "SI": "Slovenia",
	"SJ": "Svalbard and Jan Mayen", "SK": "Slovakia", "SM": "San Marino",
	"UA": "Ukraine", "VA": "Vatican City", "XK": "Kosovo",
	"AX": "Åland Islands", "TR": "Turkey",
}

// City is one searchable European city or town.
type City struct {
	Name       string   `json:"n"`
	ASCII      string   `json:"a"`
	CountryCC  string   `json:"cc"`
	Country    string   `json:"c"`
	Latitude   float64  `json:"lat"`
	Longitude  float64  `json:"lon"`
	Alternates []string `json:"alt,omitempty"`
}

// OpenInput opens a GeoNames input for parsing.
//
// path may be a plain cities5000.txt file or a .zip archive containing it. If
// path is empty, the archive at url is downloaded to a temporary file which is
// removed when the returned reader is closed.
func OpenInput(path, url string) (io.ReadCloser, error) {
	if path != "" {
		if strings.EqualFold(filepath.Ext(path), ".zip") {
			return openZip(path, "")
		}
		return os.Open(path)
	}
	if url == "" {
		url = DefaultURL
	}
	return downloadZip(url)
}

// Parse reads GeoNames cities5000 records and returns the filtered, sorted
// European city index.
func Parse(in io.Reader) ([]City, error) {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	var cities []City
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), "\t")
		if len(fields) < 19 {
			continue
		}
		countryCC := fields[8]
		country, ok := Countries[countryCC]
		if !ok {
			continue
		}
		latitude, latErr := strconv.ParseFloat(strings.TrimSpace(fields[4]), 64)
		longitude, lonErr := strconv.ParseFloat(strings.TrimSpace(fields[5]), 64)
		population, popErr := parsePopulation(fields[14])
		if latErr != nil || lonErr != nil || popErr != nil {
			continue
		}
		// Keep only the European part of Russia so the search index is not
		// flooded with Asian Russian cities.
		if countryCC == "RU" && longitude > 60 {
			continue
		}

		city := City{
			Name:      fields[1],
			ASCII:     fields[2],
			CountryCC: countryCC,
			Country:   country,
			Latitude:  round5(latitude),
			Longitude: round5(longitude),
		}
		if population >= AlternateMinPopulation {
			city.Alternates = alternates(fields[3], fields[1], fields[2])
		}
		cities = append(cities, city)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}

	sort.SliceStable(cities, func(i, j int) bool {
		return cities[i].Name < cities[j].Name
	})
	return cities, nil
}

// Write writes the city index as a tab-indented JSON array.
func Write(out io.Writer, cities []City) error {
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "\t")
	return encoder.Encode(cities)
}

func parsePopulation(field string) (int, error) {
	field = strings.TrimSpace(field)
	if field == "" {
		return 0, nil
	}
	return strconv.Atoi(field)
}

// round5 rounds x to 5 decimal places the same way Python's round(x, 5) does
// for the coordinate range used by GeoNames.
func round5(x float64) float64 {
	s := strconv.FormatFloat(x, 'f', 5, 64)
	rounded, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return x
	}
	return rounded
}

func alternates(raw, name, ascii string) []string {
	var result []string
	seen := make(map[string]struct{})
	for _, alternate := range strings.Split(raw, ",") {
		alternate = strings.TrimSpace(alternate)
		if alternate == "" || alternate == name || alternate == ascii {
			continue
		}
		if utf8.RuneCountInString(alternate) > maxAlternateLength {
			continue
		}
		if !hasASCIILetter(alternate) {
			continue
		}
		if _, ok := seen[alternate]; ok {
			continue
		}
		seen[alternate] = struct{}{}
		result = append(result, alternate)
	}
	return result
}

func hasASCIILetter(value string) bool {
	for _, r := range value {
		r = unicode.ToLower(r)
		if r >= 'a' && r <= 'z' {
			return true
		}
	}
	return false
}

func openZip(path, removePath string) (io.ReadCloser, error) {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	entry, err := findEntry(archive.File)
	if err != nil {
		archive.Close()
		return nil, err
	}
	file, err := entry.Open()
	if err != nil {
		archive.Close()
		return nil, err
	}
	return &zipReadCloser{file: file, archive: archive, removePath: removePath}, nil
}

func findEntry(files []*zip.File) (*zip.File, error) {
	for _, file := range files {
		if strings.EqualFold(filepath.Base(file.Name), ArchiveEntry) {
			return file, nil
		}
	}
	return nil, fmt.Errorf("archive does not contain %s", ArchiveEntry)
}

func downloadZip(url string) (io.ReadCloser, error) {
	client := &http.Client{Timeout: 5 * time.Minute}
	response, err := client.Get(url)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: %s", url, response.Status)
	}

	temp, err := os.CreateTemp("", "wifimap-cities-*.zip")
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	tempPath := temp.Name()
	if _, err := io.Copy(temp, response.Body); err != nil {
		temp.Close()
		os.Remove(tempPath)
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	if err := temp.Close(); err != nil {
		os.Remove(tempPath)
		return nil, fmt.Errorf("download %s: %w", url, err)
	}

	reader, err := openZip(tempPath, tempPath)
	if err != nil {
		os.Remove(tempPath)
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	return reader, nil
}

type zipReadCloser struct {
	file       io.ReadCloser
	archive    *zip.ReadCloser
	removePath string
	once       sync.Once
	err        error
}

func (z *zipReadCloser) Read(p []byte) (int, error) {
	return z.file.Read(p)
}

func (z *zipReadCloser) Close() error {
	z.once.Do(func() {
		z.err = z.file.Close()
		if err := z.archive.Close(); z.err == nil {
			z.err = err
		}
		if z.removePath != "" {
			if err := os.Remove(z.removePath); z.err == nil {
				z.err = err
			}
		}
	})
	return z.err
}
