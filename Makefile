SHELL        := /bin/bash
GO           ?= go
SUDO         ?= sudo
BUILD_DIR    := build
E2E_DIR      := e2e-tests
E2E_TIMEOUT  ?= 20m
WIFIMAPCTL   := $(abspath $(BUILD_DIR)/wifimapctl)
E2E_ARTIFACTS:= $(abspath $(BUILD_DIR)/e2e-artifacts)
NONROOT_ARTIFACTS := $(abspath $(BUILD_DIR)/e2e-nonroot-artifacts)
SUDO_USER    ?= $(shell logname 2>/dev/null || echo $(USER))
SUDO_UID     ?= $(shell id -u $(SUDO_USER) 2>/dev/null)
SUDO_GID     ?= $(shell id -g $(SUDO_USER) 2>/dev/null)

.PHONY: all build wifimap mapspike test e2e e2e-build e2e-iw e2e-nmcli e2e-kismet e2e-clean logs clean help

all: build

help:
	@echo "Targets:"
	@echo "  make build       build wifimapctl"
	@echo "  make wifimap     build the GTK app (needs libshumate)"
	@echo "  make mapspike    build the libshumate + Protomaps spike (needs libshumate)"
	@echo "  make test        run unit tests and the non-privileged e2e import test"
	@echo "  make e2e         run the privileged Wi-Fi/GPS e2e suite as root"
	@echo "  make e2e-iw      run only iw hardware tests"
	@echo "  make e2e-nmcli   run only NetworkManager hardware tests"
	@echo "  make e2e-clean   restore the known-safe Wi-Fi interface state"
	@echo "  make logs        show the latest e2e log"
	@echo "  make clean       remove build artifacts"

build:
	@mkdir -p $(BUILD_DIR)
	cd source && $(GO) build -o ../$(BUILD_DIR)/wifimapctl ./cmd/wifimapctl

wifimap: build
	@pkg-config --exists shumate-1.0 || (echo "libshumate-1.0 not found; install libshumate first"; exit 1)
	@mkdir -p $(BUILD_DIR)
	cd source && $(GO) build -tags shumate -o ../$(BUILD_DIR)/wifimap ./cmd/wifimap

mapspike:
	@pkg-config --exists shumate-1.0 || (echo "libshumate-1.0 not found; install libshumate first"; exit 1)
	@mkdir -p $(BUILD_DIR)
	cd source && $(GO) build -tags shumate -o ../$(BUILD_DIR)/wifimap-mapspike ./cmd/wifimap-mapspike

test: build
	cd source && $(GO) test ./...
	cd $(E2E_DIR) && \
		WIFIMAP_E2E_ALLOW_NONROOT=1 \
		WIFIMAPCTL="$(WIFIMAPCTL)" \
		WIFIMAP_E2E_ARTIFACTS="$(NONROOT_ARTIFACTS)" \
		WIFIMAP_E2E_DIR="$(abspath $(E2E_DIR))" \
		$(GO) test -tags e2e -run '^TestWigleImport$$' -count=1 -v .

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
		./$(BUILD_DIR)/e2e.test -test.v -test.timeout $(E2E_TIMEOUT) \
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
	$(MAKE) e2e WIFIMAP_E2E_KISMET=1

e2e-clean:
	@iface=$$(iw dev 2>/dev/null | awk '/Interface / {print $$2; exit}'); \
	if [ -z "$$iface" ]; then echo "no wireless interface found"; exit 1; fi; \
	echo "restoring known-safe state for $$iface"; \
	$(SUDO) ip link set "$$iface" down || true; \
	$(SUDO) nmcli radio wifi off || true; \
	$(SUDO) nmcli device set "$$iface" managed yes || true; \
	$(SUDO) nmcli device set "$$iface" autoconnect yes || true; \
	systemctl is-active NetworkManager

logs:
	@if [ -f $(BUILD_DIR)/e2e.log ]; then tail -n 200 $(BUILD_DIR)/e2e.log; else echo "no e2e log yet"; fi

clean:
	rm -rf $(BUILD_DIR)
