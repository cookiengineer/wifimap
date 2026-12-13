# Integrations

Wi-Fi Map integrates with several Linux subsystems. This document describes how
each integration is wired, what privileges it needs, and what data crosses the
boundary.

## Scanner matrix

| Backend | Command/API | Privileges | Signal | Notes |
| --- | --- | --- | --- | --- |
| `iw` | `iw dev <iface> scan` | root | dBm | Active scan, retries when the interface is busy |
| `nmcli` | `nmcli device wifi list` | user | percentage | Unprivileged; rescan is rate-limited by NetworkManager |
| `kismet` | Kismet REST API | user + Kismet access | dBm | Long-running capture; service or private fallback |
| `mock` | in-process | none | synthetic | Deterministic tests and demos |
| `auto` (CLI) | `iw` if root, otherwise `nmcli` | varies | varies | Default for `wifimapctl scan` |

The GUI Settings page exposes Kismet, NetworkManager, and `iw`.

## Kismet

### Data path

The Kismet backend polls:

```text
GET/POST <kismet>/devices/last-time/<since>/devices.json
```

with a selected field list. The first poll uses `since=-5`; later polls use the
last observed timestamp minus one second. The backend:

- flattens nested Kismet device JSON;
- keeps 802.11 access-point records (not clients);
- deduplicates devices by Kismet key and `last_time`;
- maps SSID, channel, frequency, RSSI, security, and last-seen age into the
  common `model.Observation` format;
- falls back from POST to GET if a Kismet build rejects field-simplified
  requests.

### Authentication

Configure either:

- an API key, sent as the `KISMET` HTTP header; or
- a username/password pair, sent with HTTP basic authentication.

Defaults come from `settings.json` or `--kismet-*` flags.

### System service

If `kismet.service` exists, the GUI starts it through `systemctl` (with sudo)
and waits for the API at `/system/status.json`. The API is considered ready on
HTTP 200; HTTP 401/403 means Kismet is running but requires authentication.

### Private fallback

If no system Kismet unit is installed, the GUI launches a transient private
instance:

1. Read `/etc/kismet/kismet.conf`.
2. Append generated HTTP credentials and bind the API to `127.0.0.1`.
3. Write the private config and runtime credentials under
   `$XDG_STATE_HOME/wifimap/kismet/` (`kismet.conf`, `runtime.json`, `home/`).
4. Start a transient `wifimap-kismet.service` through `sudo systemd-run`.
5. Run Kismet with `--no-ncurses-wrapper --no-console-wrapper -n` and
   `-c <iface>:name=wifimap`.
6. Wait for the API, then use the generated credentials for REST requests.

The unit is tied to the GUI lifetime: a monitor shell watches the application
PID and stops Kismet when the app exits or crashes. The GUI also stops the unit
during a clean shutdown. Credentials are stored with mode `0600`.

Kismet needs permission to control the wireless interface. Depending on the
distribution, NetworkManager may need to release the interface before Kismet can
enter monitor mode.

## gpsd

`gpsd` is accessed over TCP, by default `127.0.0.1:2947`:

- The provider sends `?WATCH={"enable":true,"json":true}`.
- It reads JSON lines and tracks `SKY` satellite counts.
- A `TPV` message with mode ≥ 2 and latitude/longitude becomes a fix.
- The provider maps time, altitude, EPH/EPV, speed, and track into
  `model.GPSFix`.
- Reads time out after five seconds (or the caller's deadline), and the
  connection is reopened on the next attempt.

The GUI can start `gpsd.service` through `systemctl` when `gpsd` is the selected
GPS source. If the unit is not installed, the scan continues without GPS. The
`auto` provider does not pre-start the service; it tries to connect to gpsd and
then falls back to GeoClue2.

Typical permissions: the user running gpsd or the application needs access to
the serial device (commonly the `dialout` group). `gpsd` itself usually runs as
a system service.

## GeoClue2

GeoClue2 is accessed over the D-Bus system bus:

```text
org.freedesktop.GeoClue2
/org/freedesktop/GeoClue2/Manager
```

On startup the provider requests a client, sets `DesktopId` to
`de.cookiengineer.wifimap`, requests accuracy level 5, and calls `Start`. It
then polls the client's `Location` property until a non-zero location appears
or the deadline expires, and calls `Stop` on close.

GeoClue2 can be used in two places:

- as the selected GPS provider (`--gps geoclue`); or
- as a fallback scan locator (`--gps auto` or `--gps geoclue` when local
  fingerprints fail).

The system location service decides whether the fix comes from GPS, Wi-Fi, cell
towers, or another source. It needs the user session and system service to be
configured correctly; there is no address or credential to enter in Wi-Fi Map.

## GPS provider chain

`location.New("auto", ...)` returns a chain:

```text
gpsd (if reachable) -> GeoClue2 (if available)
```

Each provider is tried in order; `ErrNoFix` moves on to the next provider. The
same chain is used by `wifimapctl --gps auto` and by the GUI when configured.

`none` disables positioning. `mock` is available to the CLI for deterministic
tests and demos (latitude, longitude, accuracy, and optional step movement).

## iw

The `iw` backend runs:

```text
iw dev <iface> scan
```

with `LC_ALL=C`. It requires root or equivalent network capabilities. The
parser extracts BSSID, SSID, frequency, channel, RSSI in dBm, and basic security
information. Busy scans are retried up to three times with a short delay.
`auto` prefers `iw` when the process is root and the binary is available.

## NetworkManager / nmcli

The `nmcli` backend requests a rescan and polls:

```text
nmcli -t -f BSSID,SSID,SIGNAL,FREQ,CHAN,SECURITY device wifi list ifname <iface>
```

NetworkManager rate-limits rescans, so a rejected rescan is not fatal: the
backend keeps polling the cached BSS list for a few seconds and returns what it
can. Signal is reported as a percentage, not dBm.

**Positioning caveat:** local fingerprint lookup and per-AP aggregate estimates
use RSSI in dBm. Scans from `nmcli` therefore record observations and sessions,
but do not by themselves produce dBm-based local fixes or AP estimates. Use
`iw`, Kismet, or the mock backend when RSSI-based positioning is required.
GPS-backed sessions from any backend can still produce own fingerprints after
aggregation only when the observations carry dBm values.

## Android USB sensor

The companion Android app can replace a local Wi-Fi adapter and GPS receiver
for live capture. It exposes a gpsd JSON server and a Kismet REST subset over
USB tethering:

```sh
wifimapctl scan \
  --backend kismet \
  --kismet http://192.168.42.129:2501 \
  --gps gpsd \
  --gps-addr 192.168.42.129:2947
```

Cell devices are exposed through the same Kismet endpoint and are stored in the
session `scans.jsonl` under the optional `cells` array. Recorded Android JSONL
sessions can be imported with `wifimap-import android` or
`wifimapctl import android`. See [android.md](android.md) for the app workflow,
MTP export, and limitations.

## systemd and sudo

`source/systemd` wraps `systemctl` for status, start, stop, and wait operations.
Unprivileged processes first try `sudo -n` so a cached sudo timestamp works
without prompting. If that fails, the GUI opens a password dialog and retries
with `sudo -S`.

The same mechanism starts `kismet.service`, `gpsd.service`, and the private
transient Kismet unit. The control CLI never prompts; it expects the caller to
have the required privileges.

## Online services

- **WiGLE API** is used by imports, seeding, and optional live AP lookup. See
  [datasets.md](datasets.md).
- **beaconDB** is used only as an optional scan locator endpoint.

Both are off unless the corresponding flags or settings are enabled. Local
fingerprints are always tried first.

## Recommended setups

| Environment | Scanner | GPS | Notes |
| --- | --- | --- | --- |
| Laptop with NetworkManager | `nmcli` | `auto` | No root needed for scanning |
| Root shell / dedicated capture box | `iw` | `gpsd` | Direct dBm scans |
| Long-running survey | `kismet` | `gpsd` or GeoClue2 | Kismet owns the interface |
| Mobile Linux (Phosh/postmarketOS) | `nmcli` | `geoclue` | System location service |
| Development / CI | `mock` | `mock` or `none` | Deterministic output |

The end-to-end harness uses `gpsfake` to feed a recorded NMEA stream into gpsd
and exercises `iw`, NetworkManager, and the importer. See
[e2e-tests/README.md](../e2e-tests/README.md).
