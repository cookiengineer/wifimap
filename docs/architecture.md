# Architecture

Wi-Fi Map is split into a GTK application, a headless control CLI, an import
CLI, and shared Go packages. The design is local-first and offline-first:
network access is only needed to download basemaps or when online lookup is
explicitly enabled.

## Design principles

- **Local data first.** Fingerprints and access-point positions in the local
  XDG data directory are consulted before any online service.
- **Offline maps.** PMTiles archives are stored in the XDG cache and served to
  libshumate over a loopback HTTP server.
- **Append-only recordings.** Scan sessions are JSONL files that can be
  inspected, replayed, aggregated, or imported elsewhere.
- **Explicit network use.** WiGLE, beaconDB, atlas downloads, and online
  lookups are opt-in.
- **Separate disposable state.** Recorded data lives in the data root, while
  atlases, derived points, and the last map view are disposable cache data.
- **Testable boundaries.** Scanner, GPS, positioning, storage, and Atlas
  components are separate packages with mock implementations.

## Component map

| Path | Responsibility |
| --- | --- |
| `source/cmds/wifimap` | GTK4/libshumate desktop application |
| `source/cmds/wifimapctl` | Headless scan, diagnostics, atlas, WiGLE, cache, and session CLI |
| `source/cmds/wifimap-import` | WiGLE KML/CSV/API-JSON, Android JSONL, and archive importer |
| `source/cmds/wifimap-mapspike` | Minimal libshumate renderer used during development |
| `source/importer` | Shared CSV/JSONL/zip import pipeline with aggregation and fingerprints |
| `source/scanner` | Scanner backend factory and interface detection |
| `source/scanner/iw` | Active scans through `iw dev <iface> scan` (root, dBm) |
| `source/scanner/nmcli` | NetworkManager scans through `nmcli` (percentage signal) |
| `source/scanner/kismet` | Kismet REST API polling |
| `source/scanner/mock` | Deterministic scanner for tests |
| `source/location` | GPS providers (`gpsd`, GeoClue2, auto chain, mock, none) |
| `source/sampler` | Scan loop tying scanner + GPS + session writer together |
| `source/store` | Session directories and append-only JSONL writers |
| `source/aggregate` | Per-session AP estimates and `wifi.json` generation |
| `source/positioning` | Local AP/fingerprint database and positioning algorithms |
| `source/beacondb` | Optional beaconDB geolocation lookup |
| `source/wigleapi` | WiGLE API client, bounded pulls, raw datasets, sanitization |
| `source/parsers/wigle` | WiGLE CSV/KML parsing and fixture/seed conversion |
| `source/parsers/android` | Android JSONL session import |
| `source/atlas` | PMTiles metadata, planning, extraction, and loopback serving |
| `source/cache` | XDG cache, points generation, map state, atlas migration |
| `source/assets` | Embedded city index and Protomaps style |
| `source/geo` | Bounds, distances, tile math, and zoom calculations |
| `source/config` | XDG settings document and atomic saves |
| `source/systemd` | Small `systemctl` wrapper for service lifecycle |
| `source/kismetlaunch` | Private transient Kismet fallback instance |
| `source/fixture` | Deterministic fixture pseudonyms |
| `source/model` | Persisted observation, fix, batch, and session structures |
| `source/bindings` | CGO bindings for GTK4 and libshumate |

## Scan pipeline

Both the GUI and `wifimapctl scan` feed the same pipeline.

```text
scanner backend
    │  Scan(ctx) -> []Observation
    ▼
sampler.Run
    │
    ├── GPS provider Current(ctx) -> GPSFix
    │       │
    │       └── writer.AppendGPS(fix)
    │
    ├── if no direct GPS fix, try locators in order:
    │       1. local positioning.DB.Locate
    │       2. GeoClue2 as a scan locator (when configured)
    │       3. beaconDB (when enabled)
    │       4. WiGLE live AP lookup (when enabled)
    │
    └── writer.AppendScan(ScanBatch)
            ├── gps.jsonl
            └── scans.jsonl
```

After a session is closed:

1. `aggregate.WriteSession` derives a weighted position and accuracy for each
   BSSID and writes `wifi.json`.
2. `positioning.AddSessionFingerprints` appends GPS-tagged scan batches to
   `fingerprints/own.jsonl`. Only direct fixes whose source is `gpsd`,
   `geoclue`, `mock`, or `android-gps` are eligible; inferred positions are
   deliberately not fed back into the fingerprint database.
3. If an atlas was active, `cache.WriteAreaPoints` rebuilds the points file for
   that atlas area.

The GUI does not scan in-process. `startScan` launches `wifimapctl scan` as a
child process with the selected backend, GPS source, atlas, and credentials.
That keeps the GTK event loop separate from blocking scans and makes the CLI the
single reference implementation.

## Positioning

`positioning.DB` is loaded from:

```text
<data>/apdb/*.jsonl
<data>/fingerprints/*.jsonl
```

`NetworkRecord` entries are known AP positions. `Fingerprint` entries are
historical scans with a known receiver position and at least three
observations.

Lookup order:

1. **Fingerprint k-nearest-neighbour** — each fingerprint sharing at least three
   BSSIDs with the current scan becomes a candidate. Matching fingerprints
   receive a score for shared APs and an RSSI difference penalty. The five best
   candidates are merged into a weighted centroid. Accuracy is at least 15 m and
   grows with candidate spread.
2. **AP centroid** — if no fingerprint matches, known AP positions are combined
   in a signal- and accuracy-weighted centroid. At least three known APs are
   required. Accuracy is at least 30 m.
3. **No match** — the locator returns `positioning.ErrNoMatch`; the next locator
   in the chain may be tried.

AP source ranking prefers local and newer data: `own` > `wigle-kml` >
`wigle`/`local`/unknown sources.

The import tools use the same database:

- `wifimapctl wigle seed` merges sanitized fixtures or raw API datasets.
- `wifimap-import csv|android|archive` writes sessions, aggregates their
  Wi-Fi and cell observations into `wifi.json`, and appends eligible own
  fingerprints.
- `wifimap-import kml|apijson|session` writes sessions or merges data.
- `cache points` materialises map points from the database and session
  aggregates.

The GTK import dialog uses the same `source/importer` package directly. It
accepts multiple zip/JSONL/CSV files in one run and displays per-file progress
and errors.

## Atlas and map pipeline

1. `assets.Cities` loads the embedded, alphabetically sorted European city
   index.
2. The Atlas tab computes bounds from the selected city and radius, estimates
   the tile count with `atlas.MakePlan`, and shows either an estimate or the
   size of an installed atlas covering those bounds.
3. A download calls `atlas.Fetch`, which extracts a bbox/zoom range from a
   Protomaps PMTiles source into the cache and writes an atlas manifest.
4. `atlas.Serve` starts a loopback PMTiles server. `assets.ProtomapsStyle`
   generates a MapLibre style whose tile URL points at that server.
5. `cache.EnsureAreaPoints` loads or regenerates the matching points file. The
   GUI filters those points by the current viewport and draws them in a
   libshumate overlay. At high zoom it also draws signal-radius circles.
6. `cache/state.json` stores the last atlas, points file, area, and map view so
   the next launch can restore the workspace.

Points are derived from three sources, in order of coverage:

- fingerprints inside the atlas bounds, grouped per BSSID;
- known AP database positions not already covered by fingerprints;
- per-session `wifi.json` aggregates for APs still not covered.

Candidates are deduplicated, outlier-trimmed around a weighted centroid, and
merged into one point per BSSID. A source stamp hash of the database, session
scans, and atlas file prevents stale points from being reused after data
changes.

## Storage layout

Data root, `$XDG_DATA_HOME/wifimap` by default:

```text
apdb/
  wigle.jsonl                 merged AP positions
fingerprints/
  own.jsonl                   GPS-tagged scans from this machine
  wigle.jsonl                 historical WiGLE fingerprints
sessions/
  <session-id>/
    session.json              metadata and provenance
    gps.jsonl                 full GPS track
    scans.jsonl               one scan batch per line
    wifi.json                 derived per-AP estimates
```

Cache root, `$XDG_CACHE_HOME/wifimap` by default:

```text
atlases/
  <area>.pmtiles
points/
  <area>.jsonl                one point per line
  <area>.meta.json            sidecar metadata and source counts
state.json                    last atlas, points file, and map view
```

Configuration and private state:

```text
$XDG_CONFIG_HOME/wifimap/settings.json
$XDG_STATE_HOME/wifimap/kismet/
  runtime.json                private fallback credentials
  kismet.conf                 generated Kismet configuration
  home/                       private Kismet home directory
```

Settings are written with mode `0600`; cache and state directories use private
permissions where credentials or raw data may be present.

## Schemas and compatibility

- `model.Version` is `1` for persisted observation, fix, and session records.
- `ScanBatch` has an optional `cells` array for GSM/WCDMA/LTE/CDMA/NR observations.
- `ScanBatch` has an optional `clients` array for monitor-mode Wi-Fi client
  sightings. `wifi.json` exposes derived `clients` summaries; they are transient
  sightings and are not given fixed-device position estimates.
- Sessions use the `wifimap/session/v1` schema.
- Points documents and sidecars use `wifimap/points/v1`.
- Atlas metadata uses `wifimap/atlas/v1`.
- Cached OSM tower data uses `wifimap/towers/v1`; aggregate `cell_sites` records
  use the `wifimap/cellmatch` site model.
- Aggregate `cell_links` records contain one scan fix and its matched tower
  position for map connection lines.
- The KML fixture index uses `wifimap/wigle-kml-index/v1`.
- The embedded city index is a JSON array of `{n,a,cc,c,lat,lon,alt?}`
  records; population is intentionally not stored.

Schema versions and the points generation counter allow derived cache data to be
regenerated when formats change.

## Concurrency and lifecycle

- The GUI polls Kismet ownership/status every three seconds and refreshes the
  viewport overlay every 400 ms while the map is active.
- Atlas tile servers are bound to `127.0.0.1:0` and closed when the atlas is
  replaced or the application exits.
- A private Kismet instance runs as a transient systemd unit. A monitor shell
  watches the application PID and stops Kismet if the GUI exits or crashes.
- `systemd` start/stop operations first try passwordless sudo (`sudo -n`) and
  fall back to a password dialog in the GUI.
- Scan cancellation sends `SIGINT` to the `wifimapctl` child; the session writer
  then completes or aborts cleanly.

## Diagnostics

- `wifimapctl doctor` reports UID, wireless interfaces, required commands,
  NetworkManager/rfkill state, routes, and whether the data root is writable.
- `--json` is available on most commands for scripting.
- `WIFIMAP_DEBUG_CACHE=1` prints points/atlas cache diagnostics.
- `WIFIMAP_DEBUG_OVERLAY=1` prints libshumate overlay diagnostics.
- `WIFIMAP_E2E_*` variables control the privileged end-to-end harness.

See [datasets.md](datasets.md) for data acquisition and import workflows,
[integrations.md](integrations.md) for Kismet/GPS/NetworkManager details, and
[toolchain.md](toolchain.md) for the developer toolchain.
