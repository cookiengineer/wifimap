# wifimap e2e tests

These tests exercise the real Wi-Fi card, gpsd/gpsfake, the `wifimapctl` CLI,
and the WiGLE importer. They live in a separate Go module and use a `replace`
directive to point at `../source`.

## Commands

```bash
make test           # unit tests + non-privileged import/aggregate test
make e2e            # privileged suite; asks for sudo
make e2e-iw         # only the iw backend
make e2e-nmcli      # only the NetworkManager backend
make e2e-kismet     # Kismet monitor-mode capture/recording test
make e2e-kismet-clean # remove a leftover monitor interface
make logs           # show the latest e2e log
```

`make e2e` builds the CLI and the test binary as your user, then runs only the
test binary under `sudo`. Artifacts are written to `build/e2e-artifacts/latest/`
and the Makefile chowns `build/` back to your user afterwards.

## Safety contract

The harness snapshots and restores:

- `nmcli device` managed/autoconnect state
- `nmcli radio` state
- `rfkill` soft/hard block state
- the interface link state
- the `nmcli connection show` profile list

It never stops or restarts NetworkManager, never modifies/deletes connection
profiles, and never touches the LAN interface. If a test is killed before
cleanup, run:

```bash
make e2e-clean
```

`make e2e-clean` removes leftover `*mon` interfaces and restores the base
interface to NetworkManager management. It does not turn the Wi-Fi radio off.

## Kismet monitor-mode test

`TestKismetMonitorCapture` uses a real monitor interface, starts a private
Kismet instance on it, records a `wifimapctl scan --backend kismet` session, and
verifies:

- Kismet's API and device table contain access points;
- `scans.jsonl` has `origin=kismet`, valid BSSIDs, dBm RSSI and no duplicate
  APs within a batch;
- `wifimapctl aggregate` writes `wifi.json` with APs and, when observed, clients;
- Kismet produced a non-empty `.kismet`/`.pcapng` capture log (the run records
  file names and sizes in `kismet-capture.json`, not the raw capture itself);
- NetworkManager stays active, the LAN stays connected, the default route
  survives and connection profiles are unchanged during and after capture.

The test is passive. It does not deauthenticate, inject frames or capture
payloads. `make e2e-kismet` is preferred because it builds as your user and
invokes sudo for the test binary; `sudo make e2e-kismet` also works, but the
build step runs as root until the target's chown step.

```bash
make e2e-kismet \
  KISMET_BASE_IFACE=wlp197s0f4u1 \
  KISMET_IFACE=wlp197s0f4u1mon
```

If `KISMET_IFACE` is omitted it defaults to `<base>mon`. If the monitor
interface already exists it is reused and left in place; otherwise the test
creates it with `iw` and removes it afterwards. This also covers the airmon-ng
case where the original interface was renamed to `...mon` and the base name no
longer exists. The test deliberately does not call `airmon-ng`, because
`airmon-ng check kill` (and some airmon-ng paths) can stop NetworkManager.

Optional variables:

```bash
KISMET_DURATION=20s
WIFIMAP_E2E_KISMET_REQUIRE_CLIENTS=1   # fail if no clients are observed
WIFIMAP_E2E_ALLOW_EMPTY=1              # tolerance for an empty RF environment
```

The deterministic client parser fixture lives in
`source/scanner/kismet/testdata/clients.json` and is exercised by
`go test ./scanner/kismet`; it does not depend on live probe traffic.

## What is tested

- `TestPreflight`: root, NetworkManager active, LAN alive, adapter modes
- `TestIWScan`: real `iw` scan, dBm values, JSONL output
- `TestNMCliScan`: real NetworkManager scan, percentage values, JSONL output
- `TestKismetFixture`: deterministic Kismet JSON fixture through the CLI,
  client parsing, session recording and aggregation (no hardware)
- `TestKismetMonitorCapture`: Kismet monitor capture, session recording,
  aggregation and NetworkManager/LAN preservation
- `TestWigleImport`: WiGLE CSV import + aggregation through the CLI
- `TestGPSD`: `gpsfake` -> gpsd -> `wifimapctl` fix capture

Set `WIFIMAP_E2E_ALLOW_EMPTY=1` if there are no access points in range.
Set `WIFIMAP_E2E_BACKENDS=iw` or `nmcli` to run a single backend.
