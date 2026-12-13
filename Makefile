APP      := Brassy Menubar
BIN      := brassy-menubar
BUNDLE   := bin/$(APP).app
ID       := io.github.brassy.menubar

.PHONY: build test app run clean

build:
	go build -trimpath -o bin/$(BIN) ./cmd/brassy-menubar

test:
	go test -race ./...

# A minimal bundle: LSUIElement keeps the app out of the Dock.
app: build
	mkdir -p "$(BUNDLE)/Contents/MacOS"
	cp bin/$(BIN) "$(BUNDLE)/Contents/MacOS/$(BIN)"
	printf '%s\n' \
	  '<?xml version="1.0" encoding="UTF-8"?>' \
	  '<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">' \
	  '<plist version="1.0"><dict>' \
	  '<key>CFBundleExecutable</key><string>$(BIN)</string>' \
	  '<key>CFBundleIdentifier</key><string>$(ID)</string>' \
	  '<key>CFBundleName</key><string>$(APP)</string>' \
	  '<key>CFBundlePackageType</key><string>APPL</string>' \
	  '<key>LSUIElement</key><true/>' \
	  '<key>NSLocalNetworkUsageDescription</key><string>Finds and plays from Brassy and other Slimproto servers on your network.</string>' \
	  '</dict></plist>' > "$(BUNDLE)/Contents/Info.plist"

run: app
	open "$(BUNDLE)"

clean:
	rm -rf bin
