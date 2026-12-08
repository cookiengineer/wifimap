# Toolchain and workflows

Wi-Fi Map keeps developer tooling in Go, split into focused modules. The goal is
that maintainers do not need Python or shell glue for normal data preparation.

## Go modules

| Directory | Module | Purpose |
| --- | --- | --- |
| `source/` | `wifimap` | Application, libraries, and all shipped CLIs |
| `toolchain/` | `wifimap-toolchain` | Developer data-generation tools |
| `e2e-tests/` | `wifimap/e2e` | Privileged hardware and integration tests |

`e2e-tests` and any future modules that need application code use a `replace`
directive to point at `../source`. The `toolchain` module is intentionally
independent and currently uses only the standard library.

## Toolchain layout

```text
toolchain/
  go.mod
  generate-cities/
    main.go                    thin CLI entry point
  internal/
    cities/
      cities.go                input handling, GeoNames parsing, JSON writer
      cities_test.go
```

The rule of thumb:

- `toolchain/<command>/main.go` parses flags and calls `internal/`.
- `toolchain/internal/<package>/` contains the implementation and tests.
- New tools get their own subdirectory and a Makefile target.

## `generate-cities`

`generate-cities` replaces the former `tools/gen-cities.py` script. It builds
`source/assets/cities-europe.json` from the GeoNames `cities5000` dump.

```bash
make generate-cities
```

Optional local input:

```bash
make generate-cities CITIES_INPUT=/path/to/cities5000.zip
make generate-cities CITIES_INPUT=/path/to/cities5000.txt
```

Direct invocation:

```bash
cd toolchain
go run ./generate-cities --help
go run ./generate-cities \
  --input /path/to/cities5000.txt \
  --output ../source/assets/cities-europe.json
```

Flags:

| Flag | Meaning |
| --- | --- |
| `--input FILE\|ZIP` | Local `cities5000.txt` or archive; empty downloads |
| `--output FILE` | Output path; default `source/assets/cities-europe.json` |
| `--url URL` | Override the GeoNames archive URL |

Behavior:

- Downloads to a temporary file (removed on close) unless `--input` is given.
- Accepts either the extracted `.txt` or the `.zip` archive.
- Filters to the supported European country list.
- Drops Asian Russia (`RU` with longitude > 60).
- Rounds latitude and longitude to five decimals.
- Keeps alternate names for cities with population ≥ 10,000.
- Sorts by name and writes pretty tab-indented JSON without population fields.
- Prints `wrote N cities to PATH`.

After regenerating, rebuild the application or CLIs so the embedded asset is
updated.

## Shipped CLIs

These live in `source/cmds/` and are built by `make build`:

### `wifimapctl`

Headless control tool. Run `wifimapctl help` or `wifimapctl <command> -h` for
details.

| Command | Purpose |
| --- | --- |
| `scan` | Scan with a chosen backend and GPS source, write a session |
| `doctor` | Report commands, interfaces, NetworkManager, rfkill, routes, data access |
| `import wigle` | Import a WiGLE CSV export as a session |
| `import android` | Import an Android JSONL session |
| `import archive` | Import a zip, JSONL, or CSV file with auto-detection |
| `sessions list` | List recorded sessions |
| `aggregate` | Rebuild `wifi.json` for a session |
| `atlas info` | Read PMTiles metadata |
| `atlas plan` | Estimate tile count and size for a bbox/zoom range |
| `atlas fetch` | Extract a regional PMTiles archive |
| `atlas serve` | Serve an archive on loopback for inspection |
| `wigle profile` | Show the configured WiGLE account |
| `wigle transactions` | List WiGLE upload transactions |
| `wigle search` | Search WiGLE networks in a bbox |
| `wigle pull` | Download a bounded raw dataset |
| `wigle sanitize` | Convert a raw dataset into pseudonymised fixtures |
| `wigle seed` | Merge fixtures or raw datasets into the local DB |
| `cache info` | List atlases, points files, and saved view state |
| `cache migrate` | Move old data-root atlases into the XDG cache |
| `cache points` | Regenerate a points file for an atlas |
| `version` | Print the build version |

### `wifimap-import`

Format-specific importer/converter:

```bash
wifimap-import kml --input DIR [--output DIR] [--data DIR]
wifimap-import csv --input FILE|DIR [--data DIR]
wifimap-import android --input FILE|DIR [--data DIR]
wifimap-import archive --input FILE.zip|FILE|DIR [--data DIR]
wifimap-import apijson --input FILE [--data DIR]
wifimap-import session --input SESSION_DIR [--data DIR]
```

`archive` auto-detects zip, Android JSONL, and WiGLE CSV inputs. CSV imports
include cell radio types by default. Both CSV and JSONL session imports are
aggregated into `wifi.json` and contribute eligible own fingerprints.

KML-specific options include `--area-map`, `--sanitize`, `--include-outliers`,
`--min-files`, `--min-observations`, and `--min-match-aps`.

### `wifimap`

GTK4 application. It launches `wifimapctl scan` internally for scans and uses
the same data, cache, and configuration roots.

## Makefile targets

| Target | Result |
| --- | --- |
| `make build` | Build `wifimapctl` and `wifimap-import` |
| `make import-tool` | Build only `wifimap-import` |
| `make wifimap` | Build the GTK app (requires libshumate) |
| `make mapspike` | Build the libshumate renderer spike |
| `make generate-cities` | Regenerate the embedded city index |
| `make kml-fixtures` | Convert raw KML into sanitized test fixtures |
| `make kml-seed` | Seed a data root from raw KML |
| `make seed-wigle` | Seed a data root from committed WiGLE fixtures |
| `make cache-migrate` | Move old atlases into the XDG cache |
| `make cache-points` | Regenerate points for `ATLAS` |
| `make test` | Unit tests, toolchain tests, and non-privileged import test |
| `make e2e` | Privileged hardware suite |
| `make e2e-iw` / `e2e-nmcli` / `e2e-kismet` | Backend-specific e2e runs |
| `make e2e-clean` | Restore the known-safe Wi-Fi interface state |
| `make logs` | Show the latest e2e log |
| `make clean` | Remove build artifacts |

## Common workflows

### Build and test

```bash
make build
make wifimap
make test
```

The GTK build checks for libshumate with `pkg-config` and fails with a clear
message when it is missing.

### Regenerate the city index

```bash
make generate-cities
cd source && go test ./assets
```

Check the generated file for tabs, no `"p"` fields, and alphabetical order.

### Convert raw WiGLE KML to fixtures

```bash
make kml-fixtures
```

Equivalent to:

```bash
./build/wifimap-import kml \
  --input testdata/wigle/raw \
  --output testdata/wigle/kml \
  --area-map testdata/wigle/kml/areas.json \
  --sanitize
```

### Seed a local positioning database

From committed sanitized fixtures:

```bash
make seed-wigle DATA=~/.local/share/wifimap
```

From raw KML:

```bash
make kml-seed DATA=~/.local/share/wifimap
```

From a WiGLE API pull:

```bash
./build/wifimapctl wigle seed --input raw.json --data ~/.local/share/wifimap
```

### Prepare an atlas and points

```bash
./build/wifimapctl atlas fetch \
  --input https://build.protomaps.com/20261207.pmtiles \
  --output ~/.cache/wifimap/atlases/berlin-de-15km.pmtiles \
  --bbox 13.18,52.38,13.63,52.66 --zoom 6-14

./build/wifimapctl cache points \
  --atlas berlin-de-15km.pmtiles \
  --data ~/.local/share/wifimap
```

### Run a headless scan

```bash
./build/wifimapctl scan \
  --backend nmcli \
  --gps auto \
  --duration 5m \
  --atlas berlin-de-15km.pmtiles
```

### Diagnose a machine

```bash
./build/wifimapctl doctor
./build/wifimapctl doctor --json
./build/wifimapctl cache info
```

## Adding a new toolchain command

1. Create `toolchain/<name>/main.go`.
2. Put the implementation in `toolchain/internal/<package>/`.
3. Add tests next to the implementation.
4. Add a Makefile target and a `make help` entry.
5. Keep the main package limited to flag parsing, file I/O, and exit codes.

Prefer the standard library. If a tool needs application packages, add:

```go
require wifimap v0.0.0

replace wifimap => ../source
```

to `toolchain/go.mod`, and keep the dependency direction explicit.

## Data safety

- Raw WiGLE datasets, credentials, and account metadata belong in private XDG
  directories, never in the repository.
- Committed fixtures must be sanitized; pseudonyms are deterministic so the
  same BSSID maps to the same value across CSV, KML, and API imports.
- The `testdata/wigle/raw/` directory is gitignored.
- Regenerating atlases or points is safe; deleting the cache does not remove
  recorded sessions or fingerprints.
- Back up the data root if sessions and the local AP database matter.
