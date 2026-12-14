SHELL        := /bin/bash
GO           ?= go
SUDO         ?= sudo
BUILD_DIR    := build
E2E_DIR      := e2e-tests
E2E_TIMEOUT  ?= 20m
E2E_TEST_RUN ?= .
WIFIMAPCTL   := $(abspath $(BUILD_DIR)/wifimapctl)
E2E_ARTIFACTS:= $(abspath $(BUILD_DIR)/e2e-artifacts)
NONROOT_ARTIFACTS := $(abspath $(BUILD_DIR)/e2e-nonroot-artifacts)
KISMET_BASE_IFACE ?= $(WIFIMAP_E2E_KISMET_BASE_IFACE)
KISMET_IFACE ?= $(WIFIMAP_E2E_KISMET_IFACE)
KISMET_DURATION ?= $(WIFIMAP_E2E_KISMET_DURATION)
KISMET_REQUIRE_CLIENTS ?= $(WIFIMAP_E2E_KISMET_REQUIRE_CLIENTS)
SUDO_USER    ?= $(shell logname 2>/dev/null || echo $(USER))
SUDO_UID     ?= $(shell id -u $(SUDO_USER) 2>/dev/null)
SUDO_GID     ?= $(shell id -g $(SUDO_USER) 2>/dev/null)
DATA         ?= $(HOME)/.local/share/wifimap
ATLAS        ?= berlin-de.pmtiles
TOOLCHAIN    := toolchain
CITIES_INPUT ?=
CITIES_OUTPUT ?= source/assets/cities-europe.json

.PHONY: all build wifimap mapspike import-tool generate-cities kml-fixtures kml-seed cache-migrate cache-points seed-wigle test e2e e2e-build e2e-iw e2e-nmcli e2e-kismet e2e-kismet-clean e2e-clean logs clean help

all: build

help:
	@echo "Targets:"
	@echo "  make build       build wifimapctl and wifimap-import"
	@echo "  make wifimap     build the GTK app (needs libshumate)"
	@echo "  make mapspike    build the libshumate + Protomaps spike (needs libshumate)"
	@echo "  make import-tool build the wifimap-import CLI"
	@echo "  make generate-cities regenerate source/assets/cities-europe.json from GeoNames"
	@echo "  make kml-fixtures convert testdata/wigle/raw KML into sanitized fixtures"
	@echo "  make kml-seed    seed $(DATA) from testdata/wigle/raw KML"
	@echo "  make cache-migrate move old atlases into the XDG cache"
	@echo "  make cache-points generate points/$(ATLAS:.pmtiles=.jsonl)"
	@echo "  make seed-wigle  seed $(DATA) from testdata/wigle"
	@echo "  make test        run unit tests and the non-privileged e2e import test"
	@echo "  make e2e         run the privileged Wi-Fi/GPS e2e suite as root"
	@echo "  make e2e-iw      run only iw hardware tests"
	@echo "  make e2e-nmcli   run only NetworkManager hardware tests"
	@echo "  make e2e-kismet  run the Kismet monitor-mode capture test"
	@echo "  make e2e-kismet-clean remove a leftover Kismet monitor interface"
	@echo "  make e2e-clean   restore the known-safe Wi-Fi interface state"
	@echo "  make logs        show the latest e2e log"
	@echo "  make clean       remove build artifacts"

build:
	@mkdir -p $(BUILD_DIR)
	cd source && $(GO) build -o ../$(BUILD_DIR)/wifimapctl ./cmds/wifimapctl
	cd source && $(GO) build -o ../$(BUILD_DIR)/wifimap-import ./cmds/wifimap-import

wifimap: build
	@pkg-config --exists shumate-1.0 || (echo "libshumate-1.0 not found; install libshumate first"; exit 1)
	@mkdir -p $(BUILD_DIR)
	cd source && $(GO) build -tags shumate -o ../$(BUILD_DIR)/wifimap ./cmds/wifimap

import-tool:
	@mkdir -p $(BUILD_DIR)
	cd source && $(GO) build -o ../$(BUILD_DIR)/wifimap-import ./cmds/wifimap-import

generate-cities:
	cd $(TOOLCHAIN) && $(GO) run ./generate-cities \
		--output "$(abspath $(CITIES_OUTPUT))"$(if $(CITIES_INPUT), --input "$(abspath $(CITIES_INPUT))")

kml-fixtures: import-tool
	./$(BUILD_DIR)/wifimap-import kml \
		--input testdata/wigle/raw \
		--output testdata/wigle/kml \
		--area-map testdata/wigle/kml/areas.json \
		--sanitize

kml-seed: import-tool
	./$(BUILD_DIR)/wifimap-import kml \
		--input testdata/wigle/raw \
		--data "$(DATA)" \
		--area-map testdata/wigle/kml/areas.json

cache-migrate: build
	./$(BUILD_DIR)/wifimapctl cache migrate --data "$(DATA)"

cache-points: build
	./$(BUILD_DIR)/wifimapctl cache points --data "$(DATA)" --atlas "$(ATLAS)"

seed-wigle: build
	./$(BUILD_DIR)/wifimapctl wigle seed --fixture testdata/wigle --data "$(DATA)"

mapspike:
	@pkg-config --exists shumate-1.0 || (echo "libshumate-1.0 not found; install libshumate first"; exit 1)
	@mkdir -p $(BUILD_DIR)
	cd source && $(GO) build -tags shumate -o ../$(BUILD_DIR)/wifimap-mapspike ./cmds/wifimap-mapspike

test: build
	cd source && $(GO) test ./...
	cd $(TOOLCHAIN) && $(GO) test ./...
	cd $(E2E_DIR) && \
		WIFIMAP_E2E_ALLOW_NONROOT=1 \
		WIFIMAPCTL="$(WIFIMAPCTL)" \
		WIFIMAP_E2E_ARTIFACTS="$(NONROOT_ARTIFACTS)" \
		WIFIMAP_E2E_DIR="$(abspath $(E2E_DIR))" \
		$(GO) test -tags e2e -run '^(TestWigleImport|TestKismetFixture)$$' -count=1 -v .

e2e-build: build
	cd $(E2E_DIR) && $(GO) test -tags e2e -c -o ../$(BUILD_DIR)/e2e.test .

e2e: e2e-build
	@mkdir -p $(E2E_ARTIFACTS)
	@set -o pipefail; \
	$(SUDO) env \
		PATH="$(PATH)" \
		HOME="$(HOME)" \
		WIFIMAPCTL="$(WIFIMAPCTL)" \
		WIFIMAP_E2E_ARTIFACTS="$(E2E_ARTIFACTS)" \
		WIFIMAP_E2E_DIR="$(abspath $(E2E_DIR))" \
		WIFIMAP_E2E_BACKENDS="$(WIFIMAP_E2E_BACKENDS)" \
		WIFIMAP_E2E_ALLOW_EMPTY="$(WIFIMAP_E2E_ALLOW_EMPTY)" \
		WIFIMAP_E2E_KISMET="$(WIFIMAP_E2E_KISMET)" \
		WIFIMAP_E2E_KISMET_BASE_IFACE="$(KISMET_BASE_IFACE)" \
		WIFIMAP_E2E_KISMET_IFACE="$(KISMET_IFACE)" \
		WIFIMAP_E2E_KISMET_DURATION="$(KISMET_DURATION)" \
		WIFIMAP_E2E_KISMET_REQUIRE_CLIENTS="$(KISMET_REQUIRE_CLIENTS)" \
		./$(BUILD_DIR)/e2e.test -test.v -test.timeout $(E2E_TIMEOUT) -test.run '$(E2E_TEST_RUN)' \
		2>&1 | tee $(BUILD_DIR)/e2e.log; \
	status=$$?; \
	if [ -n "$(SUDO_UID)" ] && [ -n "$(SUDO_GID)" ]; then \
		$(SUDO) chown -R $(SUDO_UID):$(SUDO_GID) $(BUILD_DIR); \
	fi; \
	echo "log: $(abspath $(BUILD_DIR)/e2e.log)"; \
	exit $$status

e2e-iw:
	$(MAKE) e2e WIFIMAP_E2E_BACKENDS=iw

e2e-nmcli:
	$(MAKE) e2e WIFIMAP_E2E_BACKENDS=nmcli

e2e-kismet:
	$(MAKE) e2e \
		WIFIMAP_E2E_KISMET=1 \
		E2E_TEST_RUN='^(TestPreflight|TestKismet.*)$$' \
		KISMET_BASE_IFACE='$(KISMET_BASE_IFACE)' \
		KISMET_IFACE='$(KISMET_IFACE)' \
		KISMET_DURATION='$(KISMET_DURATION)' \
		KISMET_REQUIRE_CLIENTS='$(KISMET_REQUIRE_CLIENTS)'

e2e-kismet-clean:
	@mon='$(KISMET_IFACE)'; base='$(KISMET_BASE_IFACE)'; \
	if [ -z "$$mon" ] && [ -n "$$base" ]; then mon="$${base}mon"; fi; \
	if [ -n "$$mon" ] && iw dev "$$mon" info >/dev/null 2>&1; then \
		echo "removing monitor interface $$mon"; \
		$(SUDO) ip link set "$$mon" down || true; \
		$(SUDO) iw dev "$$mon" del || true; \
	fi; \
	if [ -n "$$base" ]; then \
		$(SUDO) nmcli device set "$$base" managed yes || true; \
		$(SUDO) nmcli device set "$$base" autoconnect yes || true; \
	fi; \
	systemctl is-active NetworkManager

e2e-clean:
	@monitor_ifaces="$$(iw dev 2>/dev/null | awk '/Interface / {print $$2}' | grep 'mon$$' || true)"; \
	for mon in $$monitor_ifaces; do \
		echo "removing leftover monitor interface $$mon"; \
		$(SUDO) ip link set "$$mon" down || true; \
		$(SUDO) iw dev "$$mon" del || true; \
		base="$${mon%mon}"; \
		$(SUDO) nmcli device set "$$base" managed yes || true; \
		$(SUDO) nmcli device set "$$base" autoconnect yes || true; \
	done; \
	$(SUDO) nmcli radio wifi on || true; \
	systemctl is-active NetworkManager

logs:
	@if [ -f $(BUILD_DIR)/e2e.log ]; then tail -n 200 $(BUILD_DIR)/e2e.log; else echo "no e2e log yet"; fi

clean:
	rm -rf $(BUILD_DIR)
