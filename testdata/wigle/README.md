# WiGLE test fixtures

These files are a **sanitized, derived** subset of the account's WiGLE data,
used to seed and test the local fingerprint provider.

## API fixtures

- Source: WiGLE API `/api/v2/network/search` and `/api/v2/network/detail`
- Area: Erlangen, Germany (`10.98,49.40` to `11.10,49.48`)
- Networks: 2,105
- Observation records: 6,720
- Generated: see `metadata.json`

## KML fixtures

WiGLE disabled CSV exports, so historical uploads were downloaded as KML.
The raw KML files live in `raw/` (gitignored) and are converted into:

- `testdata/wigle/kml/berlin.json`
  - 25 source-file contributions
  - 7,507 deduplicated Wi-Fi observations
  - 4,213 network positions
  - 601 reconstructed fingerprints
- `testdata/wigle/kml/hockenheim.json`
  - 17 source-file contributions
  - 5,963 deduplicated Wi-Fi observations
  - 4,433 network positions
  - 709 reconstructed fingerprints

`testdata/wigle/kml/index.json` is the machine-readable index. The KML data is
categorized by the `areas.json` map because it cannot be inferred reliably from
the upload filenames alone. One upload (`20180515-00820.kml`) contains both
Berlin and Hockenheim observations, so the importer splits it by nearest mapped
area instead of assigning the whole file to one fixture. That mixed upload was
previously misleading when classified by its centroid: the Hockenheim points
pulled the centroid towards the Palatinate, making the Berlin portion look like
a Potsdam/Michendorf outlier.

Generate the fixtures:

```bash
make kml-fixtures
```

This is equivalent to:

```bash
./build/wifimap-import kml \
  --input testdata/wigle/raw \
  --output testdata/wigle/kml \
  --area-map testdata/wigle/kml/areas.json \
  --sanitize
```

Seed a real local data directory from the unsanitized KML files:

```bash
make kml-seed DATA=~/.local/share/wifimap
```

or directly:

```bash
./build/wifimap-import kml \
  --input testdata/wigle/raw \
  --data ~/.local/share/wifimap \
  --area-map testdata/wigle/kml/areas.json
```

## Sanitization

- BSSIDs are deterministic pseudonyms (SHA-256 based, locally administered).
- SSIDs are deterministic pseudonyms.
- Account names, transaction IDs, comments, and street addresses are removed.
- Coordinates, signal strength, channel, and observation times remain so the
  fingerprint and AP-position algorithms can be tested realistically.

Raw downloads are kept in `raw/` and are gitignored. The account API token is
never stored in this directory.

## Runtime cache

Offline atlases and map points live in the XDG cache:

```text
~/.cache/wifimap/
  atlases/
    berlin-de.pmtiles
    berlin-de-15km.pmtiles
  points/
    berlin-de.jsonl
    berlin-de-15km.jsonl
    berlin-de.meta.json
  state.json
```

The points file uses the same basename as its atlas. Loading an atlas
automatically loads or generates the matching points file:

```bash
./build/wifimap --atlas berlin-de.pmtiles --points berlin-de.jsonl
```

`--points` may be omitted; it is derived from the atlas basename. Absolute
paths are also accepted, for example to export or test an area elsewhere.

Move old atlases into the cache and regenerate Berlin points after importing
WiGLE/KML data:

```bash
make cache-migrate
make cache-points ATLAS=berlin-de.pmtiles
```

A scan started while an atlas is active uses the area name for the session and
updates the matching points file when it finishes.

## Usage

Seed a local wifimap data directory from the API fixtures:

```bash
wifimapctl wigle seed --fixture testdata/wigle --data ~/.local/share/wifimap
```

The `wifimap-import` tool also imports CSV, raw API JSON, and existing wifimap
sessions:

```bash
./build/wifimap-import csv --input WigleWifi.csv --data ~/.local/share/wifimap
./build/wifimap-import apijson --input wigle-raw.json --data ~/.local/share/wifimap
./build/wifimap-import session --input ~/.local/share/wifimap/sessions/<id> \
  --data ~/.local/share/wifimap
```

Then run a scan with local positioning enabled:

```bash
wifimapctl scan --backend mock --gps none \
  --wps-dir ~/.local/share/wifimap --once ...
```

The local provider uses fingerprints first and falls back to known AP positions.

## Licensing

WiGLE data is subject to the WiGLE End User License Agreement. Review
<https://wigle.net/eula.html> before redistributing these derived fixtures.
The BSSID/SSID pseudonymisation is intended to avoid exposing real network
identifiers and account data, but the underlying observations remain
WiGLE-derived data.
