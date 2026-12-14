# Wi-Fi Map

![Wi-Fi Map screenshot](docs/screenshot.png)

Wi-Fi Map (`wifimap`) is a local-first Wi-Fi mapping toolkit for Linux. It
records Wi-Fi observations and GPS positions, builds a local positioning
database, and renders access points on offline [Protomaps](https://protomaps.com/)
vector maps using GTK4 and libshumate.

The project ships a GTK desktop application and several Go command-line tools
for regular tasks, like importing datasets from WiGLE and other sources.

Local fingerprints, imported WiGLE data, and offline atlases work without network
access. Online lookups are optional and disabled by default.

## Features

- Allows download of selected cities and their atlases/maps inside a selectable radius.
- Reuses already-downloaded atlases and allows import of local `.pmtiles` files.
- Imports Android JSONL, WiGLE CSV, and Android export zips from the GTK header
  **Import** dialog, with batch selection, progress, and per-file status.
- Serves a loopback server that renders the tiles, w/o any internet provider.
- Allows to search for European cities, and allows the download of `.pmtiles` files.
- Supports multiple Wi-Fi scanners like `iw` (requires root), NetworkManager's `nmcli`
  (percentage signal), and Kismet's REST API.
- Kismet monitor-mode captures also record Wi-Fi client sightings (associated BSSID,
  probed SSIDs, RSSI and MAC-randomisation flag) alongside access points. Client
  data stays out of WiGLE CSV exports because WiGLE 1.6 has no client row type.
- Supports multiple GPS sources like `gpsd`, GeoClue2, and an automatic mode.
- Includes a companion Android app for USB-tethered gpsd/Kismet live sensing or
  standalone Wi-Fi + GSM/LTE recording.
- Fingerprints local-first with k-nearest-neighbor matching, then a signal-weighted
  and accuracy-weighted access-point distance.
- Detects LTE cell sites by grouping sector CIDs and matching recorded signals
  against cached OpenStreetMap communication tower positions, with green tower
  ranges and per-scan connection lines on the map.
- Supports optional beaconDB and live WiGLE lookups when explicitly enabled.
- Supports Session recording and aggregation with JSONL GPS and scan logs.
- Allows headless controls with the `wifimapctl` command that covers scanning,
  diagnostics, sessions, aggregation, atlas planning/fetching, WiGLE operations,
  and cache management. Heavily recommended for agentic use!
- Uses XDG-compliant folders, for persistent local cache, config, and storage.

## Requirements

- Linux
- Go 1.27.4 or newer
- GTK4 and libshumate for the graphical application
- `pkg-config` and a C compiler for the GTK bindings

Runtime helpers are optional and depend on the backends you use:

- `iw` and `rfkill` for direct wireless scans (requires root)
- `nmcli` for unprivileged scans
- `kismet` for long-running capture and the REST backend
- `gpsd` for serial/USB GPS receivers
- GeoClue2 for system-provided locations
- `iproute2` and `systemctl` for diagnostics and service management

On Debian/Ubuntu, the graphical build needs the development packages for GTK4
and libshumate (commonly `libgtk-4-dev` and `libshumate-dev`).

## Building: Headless

Build the command-line tools:

```bash
cd /path/to/wifimap;

make build;

./build/wifimapctl;
./build/wifimap-import;
```

The development helper for the embedded city index lives in the separate
[toolchain](./toolchain) folder:

```bash
make generate-cities;
```

See [docs/toolchain.md](docs/toolchain.md) for the full toolchain workflow.

## Building: GTK App

Build the GTK application (requires libshumate):

```bash
cd /path/to/wifimap;

make wifimap;

./build/wifimap;
```

## Quick Start

```bash
cd /path/to/wifimap;

make build wifimap;

./build/wifimap;
```

1. Open the **Atlas** tab, search for a city, choose a download radius, and
   download the atlas (or import an existing `.pmtiles` file).
2. Open **Settings** and choose a Wi-Fi scanner and GPS source.
3. Select the atlas and start a scan. Recorded sessions appear in the **Scan**
   tab, with access points drawn over the map.
4. Use the header **Import** button to batch-import Android `.zip`, `.jsonl`,
   or WiGLE `.csv` exports. The dialog shows progress and per-file status.

Headless example:

```bash
./build/wifimapctl doctor;
./build/wifimapctl scan \
  --backend nmcli \
  --gps auto \
  --duration 60s;
```

Import the committed WiGLE fixtures into a local data directory:

```bash
./build/wifimapctl wigle seed \
  --fixture testdata/wigle \
  --data ~/.local/share/wifimap;
```

## Testing

Run unit tests, the toolchain tests, and the non-privileged import/aggregate
integration test:

```bash
cd /path/to/wifimap;

make test;
```

The end-to-end suite needs real wireless hardware, `iw`, NetworkManager,
`gpsd`/`gpsfake`, Kismet, and the importer. It lives in its own Go module and
requires root for the privileged tests:

```bash
cd /path/to/wifimap;

make e2e            # full privileged suite
make e2e-iw         # only the iw backend
make e2e-nmcli      # only the NetworkManager backend
make e2e-kismet     # include the Kismet backend
make logs           # show the latest e2e log
make e2e-clean      # restore the known-safe Wi-Fi interface state
```

See [e2e-tests/README.md](e2e-tests/README.md) for details.

## Documentation

- [Architecture](docs/architecture.md) describes components, data flow, storage layout,
  and the scan/positioning/map pipelines.
- [Datasets and import workflows](docs/datasets.md) describes where to get city,
  basemap, WiGLE, and own-scan data; how to process, import, seed, and use it.
- [Android/USB sensor](docs/android.md) describes the companion Android app,
  USB-tethered gpsd/Kismet live mode, JSONL recording, and import.
- [Integrations](docs/integrations.md) describes Kismet, gpsd, GeoClue2,
  NetworkManager/iw, systemd, WiGLE, and beaconDB.
- [Toolchain](docs/toolchain.md) describes the `toolchain` module, CLIs, Makefile
  targets, and fixture/cache workflows.

## Data Storage

Default XDG locations:

```text
~/.local/share/wifimap/       sessions, AP database, fingerprints
~/.cache/wifimap/             offline atlases, points, towers, last view state
~/.config/wifimap/settings.json
~/.local/state/wifimap/kismet private Kismet fallback state
```

`--data`, `--cache`, and `--config` override the corresponding roots for the
CLIs and the application.

## Dataset Attributions

- City data is derived from the GeoNames `cities5000` dump and licensed under
  CC BY 4.0. See `source/assets/NOTICE`.
- Basemap data is (c) OpenStreetMap contributors, available under the ODbL. The
  Protomaps basemap style code is BSD-3-Clause.
- WiGLE-derived fixtures are sanitized observations subject to the WiGLE End
  User License Agreement. Do not redistribute raw WiGLE data without checking
  the current terms.
- beaconDB and WiGLE online lookup are optional and only contacted when enabled.

## License

This project is released under the AGPL-3.0-only license.
See [LICENSE.txt](LICENSE.txt) for the full license text.
