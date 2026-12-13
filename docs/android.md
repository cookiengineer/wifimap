# Android/USB sensor

The Android app lives in a separate repository folder:

```text
/home/cookiengineer/Software/cookiengineer/wifimap-app
```

It records GPS, Wi-Fi and GSM/WCDMA/LTE/CDMA/NR observations as an append-only
JSONL stream, exports WiGLE CSV, and can act as a live sensor for wifimap over
USB tethering.

## Live mode

The phone exposes two endpoints on the USB-tethering network:

| Service | Address | Protocol |
| --- | --- | --- |
| gpsd | `<phone>:2947` | gpsd JSON (`VERSION`, `TPV`, `SKY`, `?WATCH`, `?POLL`) |
| Kismet | `http://<phone>:2501` | Kismet REST subset |

The Kismet endpoint exposes:

- `GET /system/status.json`
- `GET /devices/all/devices.json`
- `GET /devices/last-time/<since>/devices.json`
- `GET /devices/by-key/<key>/device.json`

Wi-Fi devices use the normal `kismet.device.base.*` fields. Cell devices use
`kismet.device.base.type = "Cell"`, the radio type in
`kismet.device.base.phyname`, and a nested `kismet.device.base.cell` object with
MCC/MNC/LAC/CID/TAC/PCI/ARFCN and related values.

Enable USB tethering on the phone, start the live sensor in the app, then run:

```sh
wifimapctl scan \
  --backend kismet \
  --kismet http://192.168.42.129:2501 \
  --gps gpsd \
  --gps-addr 192.168.42.129:2947
```

The phone's IP is shown in the app. Tethering cannot be toggled by a normal
Android app; the app opens the system settings page instead.

## Recording mode

The app writes a single JSONL stream per session. It waits for a valid GPS fix
before creating the file. Records use a `kind` discriminator:

- `session`: device/app/settings metadata;
- `gps`: wifimap `GPSFix` fields;
- `scan`: wifimap `ScanBatch` fields plus a `cells` array;
- `session_end`: counts and status.

The canonical app-private files are:

```text
Android/data/engineer.cookie.wifimap/files/Documents/Sessions/
  2026-12-08 07-50-03.jsonl
  2026-12-08 07-50-03.csv
  2026-12-08 07-50-03.json
```

Export copies land in `Download/WifiMap/` and are visible over MTP. There is no
live WebDAV mount in the first version.

## Import into wifimap

```sh
wifimap-import android \
  --input "2026-12-08 07-50-03.jsonl" \
  --data ~/.local/share/wifimap
```

Equivalent `wifimapctl` form:

```sh
wifimapctl import android "2026-12-08 07-50-03.jsonl" \
  --data ~/.local/share/wifimap
```

The importer creates a normal wifimap session directory with `gps.jsonl`,
`scans.jsonl` (including `cells`), `session.json` and `wifi.json`, then appends
eligible `android-gps` fixes to `fingerprints/own.jsonl`. Cell observations are
aggregated into `wifi.json` and drawn on the map. Wi-Fi access points are
rendered in blue; cell towers use green. The Scan tab renders the cached OSM
communication towers as green markers and draws green connection lines from
each recorded scan fix to the matched tower. A tower only gets a range circle
when the current session has recorded observations for it; that circle is drawn
at every zoom level, with a filled center marker so the actual tower position
stays visible. Unmatched towers remain green dots. Use the “Show GSM/LTE
towers” switch to toggle that layer.

LTE cells are grouped into physical sites by eNB (`CID >> 8`). When a cached
OpenStreetMap tower file exists for the active atlas area, the app matches each
site to nearby communication towers and places the cell marker at the detected
site cluster. Populate the cache with `wifimapctl towers fetch --atlas <file>`
or `wifimapctl towers import --osm <file> --atlas <file>`.

The exported zip can be imported directly, either through the GTK **Import**
button or headlessly:

```sh
wifimap-import archive \
  --input "2026-12-08 11-10-10.zip" \
  --data ~/.local/share/wifimap
```

When a zip contains both JSONL and CSV exports of the same session, the JSONL
is imported and the matching CSV is skipped because the JSONL preserves the
full GPS track and scan batches.

The CSV can also be imported directly:

```sh
wifimap-import csv \
  --input "2026-12-08 07-50-03.csv" \
  --types WIFI,LTE,GSM,WCDMA,CDMA,NR \
  --data ~/.local/share/wifimap
```

## Signal values

- Wi-Fi `RSSI` is `ScanResult.level` in dBm, never a percentage.
- Cell `signal_dbm` is `CellSignalStrength.getDbm()`; LTE/NR RSRP/RSRQ/RSSNR
  and other raw values are kept in JSONL.
- Android's `Integer.MAX_VALUE` / `CellInfo.UNAVAILABLE` sentinels are filtered.
- WiGLE CSV uses one row per observation, with cell `Frequency` set to
  ARFCN/EARFCN/UARFCN/NRARFCN.

## Wi-Fi throttling

Android 9+ throttles `WifiManager.startScan()`. For useful live or recording
scan rates, disable **Developer options → Networking → Wi-Fi scan throttling**
on the phone. The app detects repeated scan failures and shows this hint.
