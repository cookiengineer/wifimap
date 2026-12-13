package cities

import (
	"archive/zip"
	"bytes"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// geonamesLine builds a minimal cities5000 record with the fields used by the
// parser filled in.
func geonamesLine(name, ascii, alternates, latitude, longitude, countryCC, population string) string {
	fields := make([]string, 19)
	fields[1] = name
	fields[2] = ascii
	fields[3] = alternates
	fields[4] = latitude
	fields[5] = longitude
	fields[8] = countryCC
	fields[14] = population
	return strings.Join(fields, "\t")
}

func TestParseFiltersAndSorts(t *testing.T) {
	input := strings.Join([]string{
		geonamesLine("Berlin", "Berlin", "Berlin,Berlyn,Berlyn", "52.5200081", "13.404954", "DE", "3644826"),
		geonamesLine("New York", "New_York", "", "40.71427", "-74.00597", "US", "8008278"),
		geonamesLine("Moscow", "Moskva", "", "55.75222", "37.61556", "RU", "10381222"),
		geonamesLine("Novosibirsk", "Novosibirsk", "", "55.0415", "82.9346", "RU", "1419007"),
		geonamesLine("Zeta", "Zeta", "", "50", "8", "DE", "100"),
		geonamesLine("Alpha", "Alpha", "", "50", "8", "DE", "100"),
		geonamesLine("Bad", "Bad", "", "not-a-number", "8", "DE", "100"),
	}, "\n")

	cities, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(cities) != 4 {
		t.Fatalf("got %d cities, want 4: %+v", len(cities), cities)
	}

	names := make([]string, len(cities))
	for i, city := range cities {
		names[i] = city.Name
	}
	wantNames := []string{"Alpha", "Berlin", "Moscow", "Zeta"}
	for i := range wantNames {
		if names[i] != wantNames[i] {
			t.Fatalf("names = %v, want %v", names, wantNames)
		}
	}

	berlin := cities[1]
	if berlin.Latitude != 52.52001 {
		t.Errorf("Berlin latitude = %v, want 52.52001", berlin.Latitude)
	}
	if berlin.Country != "Germany" {
		t.Errorf("Berlin country = %q, want Germany", berlin.Country)
	}
	if len(berlin.Alternates) != 1 || berlin.Alternates[0] != "Berlyn" {
		t.Errorf("Berlin alternates = %v, want [Berlyn]", berlin.Alternates)
	}
}

func TestParseAlternates(t *testing.T) {
	long80 := strings.Repeat("a", 80)
	long81 := strings.Repeat("a", 81)
	alternates := strings.Join([]string{
		"Same", "Same", "Other", "Other", "", "東京", "123", long81, long80,
	}, ",")

	t.Run("low population", func(t *testing.T) {
		input := geonamesLine("Small", "Small", "Other", "50", "8", "DE", "9999")
		cities, err := Parse(strings.NewReader(input))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if len(cities) != 1 {
			t.Fatalf("got %d cities, want 1", len(cities))
		}
		if len(cities[0].Alternates) != 0 {
			t.Errorf("alternates = %v, want none", cities[0].Alternates)
		}
	})

	t.Run("high population", func(t *testing.T) {
		input := geonamesLine("Same", "Same", alternates, "50", "8", "DE", "10000")
		cities, err := Parse(strings.NewReader(input))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if len(cities) != 1 {
			t.Fatalf("got %d cities, want 1", len(cities))
		}
		want := []string{"Other", long80}
		got := cities[0].Alternates
		if len(got) != len(want) {
			t.Fatalf("alternates = %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("alternates = %v, want %v", got, want)
			}
		}
	})
}

func TestRound5(t *testing.T) {
	cases := []struct {
		input float64
		want  float64
	}{
		{52.5200081, 52.52001},
		{13.404999, 13.405},
		{0.0000049, 0},
		{-0.0000049, math.Copysign(0, -1)},
		{0.00001, 0.00001},
		{0.0001, 0.0001},
		{52, 52},
	}
	for _, tc := range cases {
		got := round5(tc.input)
		if got != tc.want {
			t.Errorf("round5(%v) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

func TestWriteGolden(t *testing.T) {
	cities := []City{
		{
			Name:       "Zürich",
			ASCII:      "Zurich",
			CountryCC:  "CH",
			Country:    "Switzerland",
			Latitude:   47.37445,
			Longitude:  8.54104,
			Alternates: []string{"Zurich", "Zuerich"},
		},
		{
			Name:      "Zero",
			ASCII:     "Zero",
			CountryCC: "GB",
			Country:   "United Kingdom",
			Latitude:  0,
			Longitude: math.Copysign(0, -1),
		},
		{
			Name:      "Tiny",
			ASCII:     "Tiny",
			CountryCC: "FR",
			Country:   "France",
			Latitude:  1,
			Longitude: 0.00001,
		},
		{
			Name:      `A&B <C> "D"/E`,
			ASCII:     "A&B",
			CountryCC: "DE",
			Country:   "Germany",
			Latitude:  50,
			Longitude: 8,
		},
	}

	var buffer bytes.Buffer
	if err := Write(&buffer, cities); err != nil {
		t.Fatalf("Write: %v", err)
	}

	want := `[
	{
		"n": "Zürich",
		"a": "Zurich",
		"cc": "CH",
		"c": "Switzerland",
		"lat": 47.37445,
		"lon": 8.54104,
		"alt": [
			"Zurich",
			"Zuerich"
		]
	},
	{
		"n": "Zero",
		"a": "Zero",
		"cc": "GB",
		"c": "United Kingdom",
		"lat": 0,
		"lon": -0
	},
	{
		"n": "Tiny",
		"a": "Tiny",
		"cc": "FR",
		"c": "France",
		"lat": 1,
		"lon": 0.00001
	},
	{
		"n": "A&B <C> \"D\"/E",
		"a": "A&B",
		"cc": "DE",
		"c": "Germany",
		"lat": 50,
		"lon": 8
	}
]
`
	if got := buffer.String(); got != want {
		t.Fatalf("Write output mismatch\n got: %s\nwant: %s", got, want)
	}
}

func TestOpenInputPlainAndZip(t *testing.T) {
	content := []byte(geonamesLine("Berlin", "Berlin", "", "52.5200081", "13.404954", "DE", "3644826"))
	dir := t.TempDir()

	plainPath := filepath.Join(dir, "cities5000.txt")
	if err := os.WriteFile(plainPath, content, 0o644); err != nil {
		t.Fatal(err)
	}
	assertReadAll(t, plainPath, content)

	zipPath := filepath.Join(dir, "cities5000.zip")
	writeZip(t, zipPath, content)
	assertReadAll(t, zipPath, content)
}

func TestOpenInputDownload(t *testing.T) {
	content := []byte(geonamesLine("Berlin", "Berlin", "", "52.5200081", "13.404954", "DE", "3644826"))
	var archive bytes.Buffer
	writeZipBytes(t, &archive, content)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive.Bytes())
	}))
	defer server.Close()

	reader, err := OpenInput("", server.URL)
	if err != nil {
		t.Fatalf("OpenInput: %v", err)
	}
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("downloaded content = %q, want %q", got, content)
	}
}

func TestOpenInputMissingArchiveEntry(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "cities5000.zip")
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	entry, err := writer.Create("other.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte("nope")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zipPath, buffer.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	reader, err := OpenInput(zipPath, "")
	if err == nil {
		reader.Close()
		t.Fatal("OpenInput succeeded, want missing entry error")
	}
	if !strings.Contains(err.Error(), ArchiveEntry) {
		t.Fatalf("error = %v, want mention of %s", err, ArchiveEntry)
	}
}

func assertReadAll(t *testing.T, path string, want []byte) {
	t.Helper()
	reader, err := OpenInput(path, "")
	if err != nil {
		t.Fatalf("OpenInput(%s): %v", path, err)
	}
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("content = %q, want %q", got, want)
	}
}

func writeZip(t *testing.T, path string, content []byte) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writeZipBytes(t, file, content)
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func writeZipBytes(t *testing.T, out io.Writer, content []byte) {
	t.Helper()
	writer := zip.NewWriter(out)
	entry, err := writer.Create(ArchiveEntry)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
}
