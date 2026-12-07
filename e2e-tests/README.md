# wifimap e2e tests

These tests exercise the real Wi-Fi card, gpsd/gpsfake, the `wifimapctl` CLI,
and the WiGLE importer. They live in a separate Go module and use a `replace`
directive to point at `../source`.

## Commands

```bash
make test      # unit tests + non-privileged import/aggregate test
make e2e       # privileged suite; asks for sudo
make e2e-iw    # only the iw backend
make e2e-nmcli # only the NetworkManager backend
make logs      # show the latest e2e log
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
profiles, and never touches the LAN interface (`enp2s0`). If a test is killed
before cleanup, run:

```bash
make e2e-clean
```

## What is tested

- `TestPreflight`: root, NetworkManager active, LAN alive, adapter modes
- `TestIWScan`: real `iw` scan, dBm values, JSONL output
- `TestNMCliScan`: real NetworkManager scan, percentage values, JSONL output
- `TestWigleImport`: WiGLE CSV import + aggregation through the CLI
- `TestGPSD`: `gpsfake` -> gpsd -> `wifimapctl` fix capture

Set `WIFIMAP_E2E_ALLOW_EMPTY=1` if there are no access points in range.
Set `WIFIMAP_E2E_BACKENDS=iw` or `nmcli` to run a single backend.
