# Datasets and import workflows

This document describes where Wi-Fi Map data comes from, how it is processed,
where it is stored, and which commands perform each step.

## Dataset overview

| Dataset | Source | Command | Stored as |
| --- | --- | --- | --- |
| City search index | GeoNames `cities5000` | `make generate-cities` | Embedded `source/assets/cities-europe.json` |
| Basemap tiles | Protomaps PMTiles | GUI city download or `wifimapctl atlas fetch` | `~/.cache/wifimap/atlases/*.pmtiles` |
| WiGLE API pull | WiGLE API | `wifimapctl wigle pull` | raw dataset JSON |
| WiGLE CSV | WiGLE/Android export | GUI Import, `wifimap-import csv` / `wifimapctl import wigle` | session JSONL + `wifi.json` |
| Android JSONL | Wi-Fi Map Android app | GUI Import, `wifimap-import android` / `wifimapctl import android` | session JSONL + `wifi.json` |
| Scan archive | Android app export zip | GUI Import, `wifimap-import archive` | session JSONL + `wifi.json` |
| WiGLE KML | WiGLE uploads | `wifimap-import kml` | sessions or committed fixtures |
| WiGLE API JSON | sanitized/raw dataset | `wifimap-import apijson` | `apdb/` + `fingerprints/` |
| Own scans | `iw`, `nmcli`, Kismet | GUI or `wifimapctl scan` | session JSONL |
| Own fingerprints | GPS-tagged scans | automatic after scan/import | `fingerprints/own.jsonl` |
| OSM cell towers | OpenStreetMap / Overpass | `wifimapctl towers fetch` or `towers import` | `~/.cache/wifimap/towers/*.jsonl` |
| beaconDB / WiGLE lookup | Online service | `--beacondb-url` / `--wigle-live` | transient lookup result |

The data root defaults to `~/.local/share/wifimap` and the cache root to
`~/.cache/wifimap`. Both are overridable with `--data` and `--cache`.

## Graphical import

The GTK header bar has an **Import** button to the left of **Scan Wi-Fi**. It
opens a dialog that accepts multiple `.zip`, `.jsonl`, and `.csv` files in one
selection. After selecting files, press **Start**; the dialog shows a progress
bar and a status line per file, including imported Wi-Fi/cell/GPS counts and
errors. On success, **Start** changes to **Close**.

Zip archives exported by the Android app contain both formats. The importer
prefers the `.jsonl` because it preserves the full GPS track and multi-AP scan
batches, and skips the matching `.csv` to avoid a duplicate session. A zip with
only CSV data is imported as CSV.

CSV imports include Wi-Fi and cell types by default:
`WIFI,GSM,WCDMA,LTE,CDMA,NR`.

## Cell tower positions

The Protomaps basemap keeps named POIs only, so many unnamed
`man_made=tower` / `tower:type=communication` nodes are not present in the
downloaded PMTiles archive. Wi-Fi Map therefore keeps an optional, separate OSM
tower cache per atlas area:

```bash
wifimapctl towers fetch --atlas haarlem-nl-15km.pmtiles
wifimapctl towers info
```

`towers fetch` uses Overpass and needs network access once; later aggregations
reuse the cache offline. For a local OSM XML extract, use:

```bash
wifimapctl towers import --osm haarlem.osm --atlas haarlem-nl-15km.pmtiles
```

The GTK Atlas download does this automatically for the downloaded atlas bounds.
The fetch is best-effort: if Overpass is unavailable, the atlas download still
succeeds and the tower layer remains empty until the next refresh.

When tower data exists for the active area, LTE cells are grouped by eNB
(`CID >> 8`) and matched to towers using their recorded RSRP and GPS fixes.
`wifimapctl cells sites <session>` shows the detected site, sector IDs, and
candidate towers; add `--write` to store the result in the session aggregate.

## City search index

The Atlas tab searches an embedded index of European cities derived from the
GeoNames `cities5000` dump:

- Source: <https://download.geonames.org/export/dump/cities5000.zip>
- License: CC BY 4.0, © GeoNames contributors
- Output: `source/assets/cities-europe.json`
- Embedded with `go:embed` by `source/assets/cities.go`

Regenerate it with:

```bash
make generate-cities
```

The generator downloads the archive, keeps European countries, ignores Asian
Russia (`RU` with longitude > 60), rounds coordinates to five decimals, includes
alternate names for cities with a population of at least 10,000, sorts by name,
and writes tab-indented JSON without population fields.

To avoid a download, pass a local `.txt` or `.zip` file:

```bash
make generate-cities CITIES_INPUT=/path/to/cities5000.zip
```

Or invoke the tool directly:

```bash
cd toolchain
go run ./generate-cities --input /path/to/cities5000.txt \
  --output ../source/assets/cities-europe.json
```

The city index is a build-time asset, not runtime data. Rebuild the GUI or CLIs
after changing it.

## Offline basemaps

Wi-Fi Map uses Protomaps PMTiles archives. The GUI downloads a regional extract
for the selected city and radius; no internet connection is needed afterwards.

### Defaults

- Placeholder city list: embedded European index.
- Radius choices: 5, 10, 15, 25, or 50 km (default 15 km).
- Zoom range: 6–14.
- Overfetch: 5% beyond the requested bounding box.
- Cache path: `~/.cache/wifimap/atlases/<city>-<country>-<radius>km.pmtiles`.
- Tile server: loopback only (`127.0.0.1`, random port).

### GUI workflow

1. Open the **Atlas** tab.
2. Search for a city.
3. Choose a download radius.
4. Click **Download atlas** for cities without a local atlas.
5. Click a city covered by an installed atlas to center the map there.

The city row shows either an estimated download size or the actual size of an
installed atlas. Downloaded atlases are reused when they cover the selected
radius.

### CLI workflow

Plan an extraction without downloading:

```bash
./build/wifimapctl atlas plan \
  --bbox 13.18,52.38,13.63,52.66 --zoom 6-14
```

Fetch an atlas:

```bash
./build/wifimapctl atlas fetch \
  --input https://build.protomaps.com/20261207.pmtiles \
  --output ~/.cache/wifimap/atlases/berlin-de-15km.pmtiles \
  --bbox 13.18,52.38,13.63,52.66 \
  --zoom 6-14 --threads 4
```

Inspect or serve an atlas:

```bash
./build/wifimapctl atlas info ~/.cache/wifimap/atlases/berlin-de-15km.pmtiles
./build/wifimapctl atlas serve ~/.cache/wifimap/atlases/berlin-de-15km.pmtiles
```

Build the matching Wi-Fi points file:

```bash
./build/wifimapctl cache points \
  --atlas berlin-de-15km.pmtiles \
  --data ~/.local/share/wifimap
```

Import an existing `.pmtiles` file through the GUI with **Import .pmtiles**, or
copy it into the atlas cache and let the GUI refresh.

### Basemap attribution

Basemap data is © OpenStreetMap contributors and available under the ODbL.
Protomaps style code is BSD-3-Clause. See `source/assets/NOTICE`.

## WiGLE

WiGLE provides historical network and observation data. Wi-Fi Map can pull it
through the API, import CSV/KML exports, import raw API JSON, or re-import its
own sessions.

### Credentials

Set the account credentials either in the GUI **Settings → WiGLE** page or in
the environment:

```bash
export WIGLE_API_NAME=your-api-name
export WIGLE_API_TOKEN=your-api-token
```

`examples/wigle.env.example` lists the variables. Do not commit real
credentials or raw datasets. Check the current WiGLE End User License Agreement
before redistributing derived data: <https://wigle.net/eula.html>.

### API pull

`wifimapctl wigle pull` downloads bounded search results, then optionally
fetches per-BSSID detail records:

```bash
./build/wifimapctl wigle pull \
  --bbox 10.98,49.40,11.10,49.48 \
  --only-mine \
  --max-networks 5000 \
  --max-details 200 \
  --output ~/.local/share/wifimap/wigle/raw/erlangen.json
```

The raw dataset is written with restrictive permissions. Rate limits are
retried with a configurable delay. Related read-only commands:

```bash
./build/wifimapctl wigle profile
./build/wifimapctl wigle transactions
./build/wifimapctl wigle search --bbox 10.98,49.40,11.10,49.48 --limit 100
```

Import a raw dataset into the local positioning database:

```bash
./build/wifimapctl wigle seed \
  --input ~/.local/share/wifimap/wigle/raw/erlangen.json \
  --data ~/.local/share/wifimap
```

Or create a sanitized fixture set:

```bash
./build/wifimapctl wigle sanitize \
  --input ~/.local/share/wifimap/wigle/raw/erlangen.json \
  --output testdata/wigle
```

Sanitization replaces BSSIDs and SSIDs with deterministic pseudonyms and writes
`networks.jsonl`, `observations.jsonl`, and `metadata.json`.

### CSV import

```bash
./build/wifimap-import csv \
  --input WigleWifi.csv \
  --data ~/.local/share/wifimap
```

Or through the control CLI:

```bash
./build/wifimapctl import wigle WigleWifi.csv --data ~/.local/share/wifimap
```

Useful options: `--types WIFI,GSM,WCDMA,LTE,CDMA,NR`, `--since 2026-01-01`,
`--dry-run`, `--name`. CSV imports create a normal scan session with WiGLE
provenance metadata, aggregate it into `wifi.json`, and append eligible own
fingerprints.

Direct zip import:

```bash
./build/wifimap-import archive \
  --input "2026-12-08 11-10-10.zip" \
  --data ~/.local/share/wifimap
```

### KML import

WiGLE KML uploads can be converted into committed, sanitized fixtures or seeded
directly into a live data directory. Historical uploads are available from the
WiGLE uploads page at <https://wigle.net/uploads> when the account can access
them.

```bash
./build/wifimap-import kml \
  --input testdata/wigle/raw \
  --output testdata/wigle/kml \
  --area-map testdata/wigle/kml/areas.json \
  --sanitize
```

The area map assigns upload filenames to named areas and records the associated
cities and district. A single upload can contain observations from several
areas; the importer splits it by nearest mapped area instead of classifying the
whole file by its centroid.

Seed a live data directory from unsanitized KML:

```bash
./build/wifimap-import kml \
  --input testdata/wigle/raw \
  --data ~/.local/share/wifimap \
  --area-map testdata/wigle/kml/areas.json
```

Relevant options: `--sanitize`, `--include-outliers`, `--min-files`,
`--min-observations`, `--min-match-aps`. Raw KML downloads live in a gitignored
`raw/` directory.

See [testdata/wigle/README.md](../testdata/wigle/README.md) for the committed
fixture inventory and sanitization rules.

### API JSON import

```bash
./build/wifimap-import apijson \
  --input wigle-raw.json \
  --data ~/.local/share/wifimap
```

This merges AP positions and fingerprints into `apdb/` and `fingerprints/`.

### Session re-import

```bash
./build/wifimap-import session \
  --input ~/.local/share/wifimap/sessions/<id> \
  --data ~/.local/share/wifimap
```

Only GPS-tagged batches with at least three observations are imported as
fingerprints.

## Own scans

GUI and CLI scans write the same session format. A typical headless scan:

```bash
./build/wifimapctl scan \
  --backend kismet \
  --gps gpsd \
  --duration 10m \
  --atlas berlin-de-15km.pmtiles \
  --data ~/.local/share/wifimap
```

At session close, Wi-Fi Map:

1. aggregates raw observations into `wifi.json`;
2. appends eligible GPS-tagged batches to `fingerprints/own.jsonl`;
3. regenerates the active atlas points file.

The resulting AP positions and fingerprints are immediately available to local
positioning and to the points overlay.

## Optional online lookup

Online lookup is disabled unless the user enables it. When enabled:

- **beaconDB** receives nearby BSSIDs at `positioning.beacondb_url` and returns
  a latitude/longitude estimate.
- **WiGLE live lookup** queries known AP positions for BSSIDs missing from the
  local database (`--wigle-live` or the GUI setting).

Both are only used after local fingerprints fail. The current workflows perform
lookups only; they do not submit observation data to these services.

Example headless configuration:

```bash
./build/wifimapctl scan \
  --backend nmcli \
  --gps auto \
  --beacondb-url https://api.beacondb.net/v1/geolocate \
  --duration 5m
```

Only do this if you are comfortable sending nearby BSSIDs to the configured
service.

## Fixtures in the repository

`testdata/wigle` contains sanitized, derived fixtures used by unit and
integration tests:

```text
testdata/wigle/
  networks.jsonl              sanitized AP records
  observations.jsonl          sanitized historical observations
  metadata.json               source bbox and counts
  kml/
    index.json                fixture inventory
    areas.json                upload -> area mapping
    berlin.json, hockenheim.json
```

Generate sanitized KML fixtures:

```bash
make kml-fixtures
```

Seed a real data directory from the raw KML files:

```bash
make kml-seed DATA=~/.local/share/wifimap
```

Seed from the committed API fixtures:

```bash
make seed-wigle DATA=~/.local/share/wifimap
```

## Cache maintenance

```bash
./build/wifimapctl cache info
./build/wifimapctl cache migrate --data ~/.local/share/wifimap
./build/wifimapctl cache points --atlas berlin-de-15km.pmtiles
```

- `cache info` lists atlases, points files, and the saved map view.
- `cache migrate` moves old atlases from the data root into the XDG cache.
- `cache points` regenerates a points file from the current database.

Deleting the cache is safe: atlases and points can be downloaded or rebuilt.
Deleting the data root removes recorded sessions, the AP database, and
fingerprints, so back it up if it matters.
