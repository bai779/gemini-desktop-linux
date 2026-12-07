.DEFAULT_GOAL := help

DEV_DEBUG_PORT ?= 9224
DEV_INSPECT_PORT ?=
DEV_ISOLATED ?= 0
DEV_TOOL_LOG ?= names
DEV_TAIL_LOGS ?= 1
DEV_LOG_LEVEL ?=
DEV_CHROMIUM_LOG ?= 1
DEV_ARGS ?=
ELECTRON_VERSION ?= 44.11.2
FROM_TAG ?= 0
PKGVER ?=
PKGREL ?=
CRX_URL ?=
CRX_SHA256 ?=
MSG ?=

.PHONY: help dev test check-upstream build build-arch build-deb build-rpm build-appimage bump publish publish-aur clean clean-all

help:
	@echo "Gemini Desktop Linux workflow targets:"
	@echo "  make dev             Stage debug build and launch Electron (CDP port: $(DEV_DEBUG_PORT))"
	@echo "  make test            Run JS syntax check, Go tests, and cargo check"
	@echo "  make check-upstream  Check for Windows and macOS upstream updates"
	@echo "  make build           Build .pkg.tar.zst, .deb, .rpm, and AppImage into dist/"
	@echo "  make build-arch      Build Arch Linux package (.pkg.tar.zst) into dist/"
	@echo "  make build-deb       Build Debian/Ubuntu package (.deb) into dist/"
	@echo "  make build-rpm       Build Fedora/RHEL package (.rpm) into dist/"
	@echo "  make build-appimage  Build standalone AppImage into dist/"
	@echo "  make bump            Update PKGBUILD/.SRCINFO version, commit, and create git tag"
	@echo "  make publish         Push main + tag so CI builds GitHub Release and syncs AUR"
	@echo "  make publish-aur     Manually generate, verify, and push all AUR packages"
	@echo "  make clean           Remove dist/, .tmp/dev/, and .tmp/build/ (keep .tmp/cache/)"
	@echo "  make clean-all       Remove dist/ and all .tmp/ build & download caches"
	@echo ""
	@echo "Options:"
	@echo "  DEV_DEBUG_PORT=9224  Chrome DevTools port for make dev (0 to disable)"
	@echo "  DEV_INSPECT_PORT=... Node inspector port for Electron main process"
	@echo "  DEV_ISOLATED=1       Isolate XDG config/data/state dirs under .tmp/dev/home"
	@echo "  DEV_TOOL_LOG=names   Connector tool call logging: off, names (default), or full"
	@echo "  DEV_TAIL_LOGS=1      Stream connector.log and gemini.log to terminal (0 to disable)"
	@echo "  DEV_LOG_LEVEL=...    Optional Electron main log level (e.g. debug)"
	@echo "  DEV_CHROMIUM_LOG=1   Enable Chromium --enable-logging to chromium.log (0 to disable)"
	@echo "  DEV_PREPARE_ONLY=1   Stage debug build and run N-API smoke check without GUI"
	@echo "  ELECTRON_VERSION=... Bundled Electron version for deb/rpm/AppImage (default: $(ELECTRON_VERSION))"
	@echo "  FROM_TAG=1           Build Arch package directly from PKGBUILD git tag source"
	@echo "  PKGVER=...           Target pkgver for make bump (default: keep current)"
	@echo "  PKGREL=...           Target pkgrel for make bump (default: increment or 1)"
	@echo "  CRX_URL=...          Upstream CRX3 URL override when bumping pkgver"
	@echo "  CRX_SHA256=...       Upstream CRX3 sha256 (auto-computed from CRX_URL if omitted)"
	@echo "  MSG=\"...\"            Optional summary for bump/publish commit & tag messages"

dev:
	@DEV_DEBUG_PORT="$(DEV_DEBUG_PORT)" \
	DEV_INSPECT_PORT="$(DEV_INSPECT_PORT)" \
	DEV_ISOLATED="$(DEV_ISOLATED)" \
	DEV_TOOL_LOG="$(DEV_TOOL_LOG)" \
	DEV_TAIL_LOGS="$(DEV_TAIL_LOGS)" \
	DEV_LOG_LEVEL="$(DEV_LOG_LEVEL)" \
	DEV_CHROMIUM_LOG="$(DEV_CHROMIUM_LOG)" \
	DEV_ARGS="$(DEV_ARGS)" \
	bash scripts/build.sh dev

test:
	@bash scripts/build.sh test

check-upstream:
	@uv run python scripts/check_upstream.py

build:
	@ELECTRON_VERSION="$(ELECTRON_VERSION)" FROM_TAG="$(FROM_TAG)" bash scripts/build.sh all

build-arch:
	@FROM_TAG="$(FROM_TAG)" bash scripts/build.sh arch

build-deb:
	@ELECTRON_VERSION="$(ELECTRON_VERSION)" bash scripts/build.sh deb

build-rpm:
	@ELECTRON_VERSION="$(ELECTRON_VERSION)" bash scripts/build.sh rpm

build-appimage:
	@ELECTRON_VERSION="$(ELECTRON_VERSION)" bash scripts/build.sh appimage

bump:
	@PKGVER_OVERRIDE="$(PKGVER)" \
	PKGREL_OVERRIDE="$(PKGREL)" \
	CRX_URL_OVERRIDE="$(CRX_URL)" \
	CRX_SHA256_OVERRIDE="$(CRX_SHA256)" \
	MSG="$(MSG)" \
	bash scripts/release.sh bump

publish:
	@MSG="$(MSG)" bash scripts/release.sh publish

publish-aur:
	@MSG="$(MSG)" bash scripts/release.sh publish-aur

clean:
	@rm -rf dist .tmp/dev .tmp/build

clean-all: clean
	@rm -rf .tmp/cache
