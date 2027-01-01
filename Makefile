# STR Makefile
# Targets:
#   make build              local binary for the current platform
#   make build-arm          armv7l (SoundTouch 10/20/30, real target)
#   make build-arm64        arm64 (reserve)
#   make build-all          all architectures
#   make winformat-embed    cross-compile the FAT32 helper and drop
#                           it into sticksetup/embedded/ so go:embed
#                           picks it up. Cross-compiles from any host.
#   make agent-embed        same idea for the ARM stick agent that
#                           the desktop app embeds via go:embed.
#   make engine-embed       pull the latest release's go-librespot Spotify
#                           engine into the embed slot so a LOCAL desktop
#                           build can push it to the box after an OTA. A clean
#                           checkout ships a 0-byte stub, so without this a
#                           fleet roll from a dev build leaves boxes without
#                           Spotify. Restore the stub before committing.
#   make shim-embed         fill usb-stick/str-shim.so (tracked as an empty
#                           stub): compiled with zig when it is installed,
#                           otherwise downloaded from the latest release and
#                           checked against its SHA256SUMS. The wails and
#                           strctl targets run it.
#   make wails-dev          run the desktop app in dev mode with the
#                           embedded helpers freshly built. The one
#                           command you run for everyday work.
#   make wails-build        production build of the desktop app
#                           with embedded helpers and version stamp.
#   make share-targets      pull the share target registry from
#                           st-reborn.de into the desktop app and the
#                           phone remote (checked against the website's
#                           rules, then committed).
#                           SHARE_TARGETS_FILE=<path> reads a local copy.
#   make display-font       regenerate the speaker display font tables from
#                           the pinned Inter release (go generate).
#   make phone-page         regenerate internal/webui/assets/index.html.gz,
#                           the compressed phone remote the agent embeds,
#                           from index.html (go generate; a no-op when it is
#                           current). The agent build targets run it first.
#   make test               go test ./...
#   make vet                go vet ./...
#   make tidy               go mod tidy
#   make clean              wipe build outputs (keeps stubs)

BINARY      := streborn
PKG         := ./cmd/agent
BIN_DIR     := bin
VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
BUILD_STAMP ?= $(shell date '+%Y-%m-%d-%H%M')

# Freeze both, once. `?=` creates a RECURSIVELY expanded variable, so
# `$(shell ...)` re-runs at every single reference: measured 2026-09-08, two
# references a millisecond apart returned different values. That matters because
# `wails-build` stamps the embedded ARM agent in one recipe line and the app
# itself in the next, minutes later. Cross a minute boundary and the app is
# stamped newer than the agent it just installed, so the version comparison
# reads a freshly updated speaker as out of date and the OTA banner never
# clears. (git describe re-runs too, and agent-embed writes into the tracked
# embed slot, so a clean checkout could even go from "v0.9.76" to
# "v0.9.76-dirty" between the two lines.) These two lines keep the ?= override
# semantics for the environment and the command line, and pin the result.
VERSION     := $(VERSION)
BUILD_STAMP := $(BUILD_STAMP)
LDFLAGS     := -s -w -X main.version=$(VERSION) -X main.buildStamp=$(BUILD_STAMP)
# The speaker agent is built with the json/v2 experiment switched OFF. Since
# Go 1.27 encoding/json is layered on encoding/json/v2 by default, which adds
# about 450 KB to the stripped armv7l agent, and speakers with 27 MB of NAND
# are down to ~2 MB free. The agent uses only the encoding/json v1 API, so
# nothing is lost. Keep in sync with build.yml / release.yml (agent builds).
# Revisit if Go drops the experiment: an unknown GOEXPERIMENT then fails the
# build loudly rather than silently growing the binary.
AGENT_GOEXPERIMENT := nojsonv2
# The agent's two largest packages are compiled without inlining, which makes
# the armv7l agent about 410 KB smaller on flash. They hold mostly handlers and
# decisions. A few loops over single bytes or samples are among them too
# (naturalLess in librarysort.go, batteryChime, mp3length.go), short enough not
# to matter. The packages that work through audio all the time
# (internal/streamproxy, internal/spotify, internal/oled) and the standard
# library keep inlining, so do not widen this to "all" or to the whole module
# without measuring. Behaviour, function names and line numbers in a stack trace
# are unaffected. Keep in sync with build.yml and release.yml (agent builds);
# cmd/inlinecheck fails there when the flags had no effect.
AGENT_GCFLAGS := -gcflags=github.com/JRpersonal/streborn/cmd/agent=-l -gcflags=github.com/JRpersonal/streborn/internal/webui=-l
# Do not try to keep symbols in the desktop app by removing -s -w here: Wails
# appends its own "-w -s" after ours whenever it builds in production mode
# (wails v2.13.0 pkg/commands/build/base.go:255), so the flags come back and the
# binary is byte for byte identical. Measured 2026-08-17 while looking for ways
# to reduce antivirus false positives on the Windows build.
APP_LDFLAGS := -s -w -X main.appVersion=$(VERSION) -X main.appBuild=$(BUILD_STAMP)
GO          ?= go

# Wails needs WebKitGTK, and distributions have moved on: Fedora 44 ships only
# webkit2gtk4.1-devel, with no 4.0 package at all. Wails v2 still defaults its
# pkg-config to webkit2gtk-4.0 (+ libsoup-2.4), so a Linux build without this
# tag dies at cgo with "Package webkit2gtk-4.0 was not found". The tag switches
# it to webkit2gtk-4.1 + libsoup-3.0. release.yml passes exactly the same tag
# for linux/amd64; only the local build was missing it. Linux-only, because the
# tag gates linux build files and macOS/Windows have no use for it.
ifeq ($(shell uname -s),Linux)
WAILS_TAGS  ?= webkit2_41
endif
WAILS_TAGFLAG := $(if $(WAILS_TAGS),-tags $(WAILS_TAGS),)

# Some Windows make builds do not pass the inherited environment into recipe
# sub-shells: TMP/TEMP vanish (Go dies with "mkdir C:\WINDOWS\go-buildN:
# Zugriff verweigert") and even USERPROFILE/GOPATH disappear ("module cache
# not found"). Recurring since 2026-07-26. Two-part durable fix: pin Go's
# scratch dir to a repo-local folder that needs no environment at all, and
# force-export the variables Go derives its defaults from. Explicitly
# exported make variables DO reach the sub-shell even when plain inherited
# ones do not. Harmless on Linux/macOS/CI (values pass through unchanged).
export GOTMPDIR := $(CURDIR)/.gotmp
$(shell mkdir -p $(CURDIR)/.gotmp)
export HOME USERPROFILE TMP TEMP APPDATA LOCALAPPDATA GOPATH GOMODCACHE GOCACHE GOFLAGS PATH

# Embed targets — must exist before go:embed in desktop-app/agentbin
# and sticksetup respectively. CI overwrites the empty stubs that
# are checked in; these targets do the same locally.
WINFORMAT_OUT := sticksetup/embedded/winformat.exe
AGENT_EMBED_OUT := desktop-app/agentbin/streborn-armv7l
ENGINE_EMBED_OUT := desktop-app/agentbin/go-librespot-armv7l
SHIM_EMBED_OUT := usb-stick/str-shim.so

.PHONY: all build build-arm build-arm64 build-all \
        winformat-embed agent-embed engine-embed shim-embed shim-embed-try winres wails-dev wails-build strctl \
        share-targets display-font phone-page test vet tidy clean

all: build

build: phone-page
	@mkdir -p $(BIN_DIR)
	GOEXPERIMENT=$(AGENT_GOEXPERIMENT) $(GO) build -trimpath $(AGENT_GCFLAGS) -ldflags="$(LDFLAGS)" -o $(BIN_DIR)/$(BINARY) $(PKG)

# GOARM=5, not 7, on purpose. Some early SoundTouch units (seen on an
# older ST20 on 2017 firmware, issue #302) have a CPU/kernel without
# working VFP hardware float. A GOARM=6/7 binary emits VFP instructions
# and SIGILLs at the first stdlib float touch (os.init), crash-looping
# the agent and soft-bricking the box. GOARM=5 is pure software float
# with kernel-helper atomics: no ARMv7-optional instructions, so it runs
# on every SoundTouch CPU revision (a compat superset of GOARM=7). The
# agent does no heavy FP, so the softfloat cost is negligible. Keep this
# in sync with release.yml / build.yml (goarm matrix) and agent-embed.
build-arm: phone-page
	@mkdir -p $(BIN_DIR)
	GOOS=linux GOARCH=arm GOARM=5 CGO_ENABLED=0 GOEXPERIMENT=$(AGENT_GOEXPERIMENT) \
		$(GO) build -trimpath $(AGENT_GCFLAGS) -ldflags="$(LDFLAGS)" -o $(BIN_DIR)/$(BINARY)-armv7l $(PKG)

build-arm64: phone-page
	@mkdir -p $(BIN_DIR)
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 GOEXPERIMENT=$(AGENT_GOEXPERIMENT) \
		$(GO) build -trimpath $(AGENT_GCFLAGS) -ldflags="$(LDFLAGS)" -o $(BIN_DIR)/$(BINARY)-arm64 $(PKG)

build-all: build build-arm build-arm64

# Cross-compiled, no CGO — works from Windows, Linux or macOS host.
# Drops the real binary into the embed slot so the next `go build`
# of the package picks it up; without this the stub stays empty
# and sticksetup.formatVolume errors with "winformat Helper fehlt".
winformat-embed:
	@mkdir -p $(dir $(WINFORMAT_OUT))
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 \
		$(GO) build -trimpath -ldflags="-s -w" -o $(WINFORMAT_OUT) ./cmd/winformat
	@echo "embedded $$(stat -c %s $(WINFORMAT_OUT) 2>/dev/null || stat -f %z $(WINFORMAT_OUT)) bytes into $(WINFORMAT_OUT)"

# Cross-compile the stick agent for the real ARMv7l target and
# drop it into desktop-app/agentbin so the desktop app's go:embed
# picks it up. Required for OTA-from-app to actually push a binary.
agent-embed: phone-page
	@mkdir -p $(dir $(AGENT_EMBED_OUT))
	GOOS=linux GOARCH=arm GOARM=5 CGO_ENABLED=0 GOEXPERIMENT=$(AGENT_GOEXPERIMENT) \
		$(GO) build -trimpath $(AGENT_GCFLAGS) -ldflags="$(LDFLAGS)" -o $(AGENT_EMBED_OUT) $(PKG)
	@echo "embedded $$(stat -c %s $(AGENT_EMBED_OUT) 2>/dev/null || stat -f %z $(AGENT_EMBED_OUT)) bytes into $(AGENT_EMBED_OUT)"

# Pull the latest release's go-librespot Spotify engine into the embed slot so a
# LOCAL wails build can re-deliver it to a box after an OTA, exactly like a
# release build does. Only CI fills this slot normally; a clean checkout keeps a
# 0-byte stub, so a fleet roll from a dev build otherwise leaves every box with
# Spotify missing (the agent OTA drops the ~16 MB engine to fit and the dev app
# has nothing to push back). Run this once before `make wails-build` /
# `make wails-dev` when you want a fleet-capable dev build; agent-embed rebuilds
# only the agent, so the fetched engine survives later wails builds.
#
# The filled binary is a tracked stub like the agent one: RESTORE IT with
# `git checkout -- $(ENGINE_EMBED_OUT)` before committing (the release-skill
# triage does this too). Needs the gh CLI and a network connection.
engine-embed:
	@command -v gh >/dev/null 2>&1 || { echo "engine-embed needs the gh CLI (https://cli.github.com)"; exit 1; }
	@tag=$$(gh release view --repo JRpersonal/streborn --json tagName --jq .tagName 2>/dev/null); \
	if [ -z "$$tag" ]; then echo "engine-embed: could not read the latest release tag (is gh authenticated?)"; exit 1; fi; \
	echo "engine-embed: fetching go-librespot-armv7l from release $$tag"; \
	gh release download "$$tag" --repo JRpersonal/streborn -p go-librespot-armv7l -D $(dir $(ENGINE_EMBED_OUT)) --clobber
	@echo "embedded $$(stat -c %s $(ENGINE_EMBED_OUT) 2>/dev/null || stat -f %z $(ENGINE_EMBED_OUT)) bytes into $(ENGINE_EMBED_OUT) -- restore the stub with 'git checkout -- $(ENGINE_EMBED_OUT)' before committing"

# Fill the tracked empty shim stub. Restore it with
# `git checkout -- $(SHIM_EMBED_OUT)` before committing, like the other stubs.
shim-embed:
	@sh usb-stick/shim/embed.sh $(SHIM_EMBED_OUT)

# The same for the builds below: without zig and without a network they still
# go through. Such a build leaves the shim out and logs that.
shim-embed-try:
	@sh usb-stick/shim/embed.sh $(SHIM_EMBED_OUT) || \
		echo "WARNING: no speaker shim in this build, it will be left out of sticks and installs"

# Run the desktop app in dev mode with embedded helpers freshly
# built so format and OTA features actually work locally. The
# `-reloaddirs ..` flag makes wails dev rebuild the Go backend
# when a file in the root module (discovery, internal, cmd)
# changes — not just the desktop-app dir.
wails-dev: winformat-embed agent-embed shim-embed-try
	cd desktop-app && wails dev \
		$(WAILS_TAGFLAG) \
		-ldflags "$(APP_LDFLAGS)" \
		-reloaddirs ".."

# Generate the Windows resource ourselves: icon, manifest AND the version
# block. Wails writes the first two and silently skips the third, which left
# every released Windows binary with no publisher, product name or version at
# all. That is what the first-run warning shows, and it is one of the things an
# antivirus heuristic weighs. The Go linker refuses two resource sections, so
# this replaces the Wails one and the build below passes -nopackage. Windows
# only: on macOS packaging is what builds the .app bundle.
winres:
	cd desktop-app && $(GO) run ./cmd/winresgen \
		-out rsrc_windows_amd64.syso \
		-version "$(VERSION)" \
		-comments "SoundTouch Reborn. Unofficial, not affiliated with or endorsed by Bose."

# Production-style local build. Embed slots populated, version
# stamps wired in. Outputs to desktop-app/build/bin/.
wails-build: winformat-embed agent-embed shim-embed-try winres
	cd desktop-app && wails build \
		$(WAILS_TAGFLAG) \
		-ldflags "$(APP_LDFLAGS)" \
		-trimpath \
		-clean \
		-nopackage
	cd desktop-app && if [ -f "build/bin/ST Reborn.exe" ]; then $(GO) run ./cmd/peswaprun "build/bin/ST Reborn.exe"; fi

# strctl, the command-line tool for AI agents and scripts (docs/AUTOMATION.md):
# the desktop app's package built with -tags strctl, so it runs the very Go code
# behind the app's install and update buttons. Of the embeds it needs only the
# stick files with the shim (a speaker update rewrites an inserted stick). No
# frontend, no cgo: it downloads its own release's agent and engine and verifies them before
# installing anything. Same version stamp as the app (APP_LDFLAGS).
STRCTL_EXE := $(shell $(GO) env GOEXE)
strctl: shim-embed-try
	@mkdir -p $(BIN_DIR)
	cd desktop-app && CGO_ENABLED=0 $(GO) build -tags strctl -trimpath \
		-ldflags "$(APP_LDFLAGS)" -o ../$(BIN_DIR)/strctl$(STRCTL_EXE) .

# Regenerate the supplemental root certificates the agent embeds, from the
# tracked Mozilla bundle. The pinned list lives in the script, so every change
# to what STR trusts is a reviewed edit rather than a silent refresh.
ca-roots:
	python internal/tlsgen/extractroots.py

# Regenerate the speaker display's font tables (internal/oled/smoothfont_data.go)
# from the pinned Inter release. The generator is its own module, so its
# rasteriser never reaches the agent binary.
display-font:
	$(GO) generate ./internal/oled

# The agent embeds the phone remote gzip-compressed (internal/webui/embed.go):
# this rebuilds assets/index.html.gz after an edit to assets/index.html, so a
# local agent build never ships a stale page. It leaves a current file alone.
# CI builds with plain `go build` from the committed .gz, and the webui tests
# (TestPhonePageGzMatchesTheSource) fail when it was not regenerated, so commit
# the .gz together with every index.html change.
phone-page:
	$(GO) generate ./internal/webui


# The app never fetches the share registry at runtime. This refreshes the
# committed copies in desktop-app/frontend/src/data/share-targets.json and
# internal/webui/assets/share.json; a new website target reaches the app and
# the phone remote with this and a rebuild, no code change.
share-targets:
	cd desktop-app/frontend && node scripts/sync-share-targets.mjs $(if $(SHARE_TARGETS_FILE),--file $(abspath $(SHARE_TARGETS_FILE)))

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

tidy:
	$(GO) mod tidy

clean:
	rm -rf $(BIN_DIR)
	rm -rf desktop-app/build/bin
# Raspberry Pi as a speaker of its own (#1670): a standalone daemon, not the
# SoundTouch stick agent. build-pi is for 64-bit Raspberry Pi OS (Pi 3, 4, 5,
# Zero 2 W), build-pi-arm for 32-bit Raspberry Pi OS (armv7l). Run with
# -player none for a dry run without audio output. See docs/PI-SPEAKER.md.
build-pi:
	@mkdir -p $(BIN_DIR)
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 GOEXPERIMENT=$(AGENT_GOEXPERIMENT) \
		$(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $(BIN_DIR)/streborn-pi-arm64 ./cmd/pi

build-pi-arm:
	@mkdir -p $(BIN_DIR)
	GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 GOEXPERIMENT=$(AGENT_GOEXPERIMENT) \
		$(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $(BIN_DIR)/streborn-pi-armv7l ./cmd/pi

.PHONY: build-pi build-pi-arm
