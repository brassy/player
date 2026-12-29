.PHONY: check run build app install test race vet lint fmt fmt-check audit notices notices-check release-notes clean

APP      := Brassy Menubar
BINARY   := brassy-menubar
BUNDLE   := bin/$(APP).app
ID       := io.github.brassy.menubar
PKG      := github.com/brassy/player
VERSION  := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT   := $(shell git rev-parse --verify -q HEAD)
DATE     := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS  := -X $(PKG)/internal/version.Version=$(VERSION) \
            -X $(PKG)/internal/version.Commit=$(COMMIT) \
            -X $(PKG)/internal/version.Date=$(DATE)
PRETTIER := npx --yes prettier@3.10.3

# The gate before every commit; CI also runs audit.
check: vet lint test build

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/$(BINARY)

# A minimal bundle: LSUIElement keeps the app out of the Dock.
app: build
	mkdir -p "$(BUNDLE)/Contents/MacOS"
	cp bin/$(BINARY) "$(BUNDLE)/Contents/MacOS/$(BINARY)"
	printf '%s\n' \
	  '<?xml version="1.0" encoding="UTF-8"?>' \
	  '<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">' \
	  '<plist version="1.0"><dict>' \
	  '<key>CFBundleExecutable</key><string>$(BINARY)</string>' \
	  '<key>CFBundleIdentifier</key><string>$(ID)</string>' \
	  '<key>CFBundleName</key><string>$(APP)</string>' \
	  '<key>CFBundlePackageType</key><string>APPL</string>' \
	  '<key>LSUIElement</key><true/>' \
	  '<key>NSLocalNetworkUsageDescription</key><string>Finds and plays from Brassy and other Slimproto servers on your network.</string>' \
	  '</dict></plist>' > "$(BUNDLE)/Contents/Info.plist"

run: app
	open "$(BUNDLE)"

# Into $GOBIN, ~/go/bin by default; version stamped like `build`.
install:
	go install -trimpath -ldflags "$(LDFLAGS)" ./cmd/$(BINARY)

# With the race detector, as CI runs them; those that need ffmpeg skip
# without it.
test:
	go test -race ./...

race: test

vet:
	go vet ./...

lint:
	golangci-lint run

# Go through the formatters .golangci.yml enables, so `make lint` agrees;
# Prettier for Markdown, YAML, JSON and JS. CI runs fmt-check.
fmt:
	golangci-lint fmt
	$(PRETTIER) --write --log-level warn .

fmt-check:
	$(PRETTIER) --check --log-level warn .

# Vulnerabilities the code can reach, from the Go vulnerability database.
audit:
	go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...

# THIRD_PARTY_NOTICES.md from the modules the app links, after a licence
# check; CI runs notices-check, which fails when the file is stale.
notices:
	@scripts/notices.sh --cgo

notices-check:
	@scripts/notices.sh --check --cgo

release-notes:
	@test -n "$(TAG)" || { echo "usage: make release-notes TAG=vX.Y.Z" >&2; exit 2; }
	@scripts/release-notes.sh "$(TAG)"

clean:
	rm -rf bin
