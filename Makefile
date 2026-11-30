# Build a release for the Pi Zero 2 W (64-bit Pi OS Lite):
#   make dist   → dist/pi-musicbox-arm64.tar.gz
# Copy it to the Pi, unpack, and run: sudo ./pi-musicbox/install-pi.sh
#
# The web UI is built with Node in Docker, so only Go and Docker are needed.
# With Node installed locally: make NPM=npm

GOFLAGS := -trimpath -ldflags=-s
OUT     := dist/pi-musicbox

NODE_IMAGE := node:24.22.3-alpine
NPM        ?= docker run --rm -v $(CURDIR)/web:/app -w /app $(NODE_IMAGE) npm

.PHONY: test web dist clean

test:
	go vet ./...
	go test -race ./...

web:
	cd web && $(NPM) ci --no-audit --no-fund
	cd web && $(NPM) run check
	cd web && $(NPM) run build

dist: test web
	rm -rf $(OUT)
	mkdir -p $(OUT)/bin
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build $(GOFLAGS) -o $(OUT)/bin/ ./cmd/musicboxd ./cmd/musicbox-schedule ./cmd/musicbox-helper
	cp -R packaging $(OUT)/
	cp -R web/dist $(OUT)/web
	mv $(OUT)/packaging/install-pi.sh $(OUT)/
	cp cmd/musicbox-schedule/example.json $(OUT)/schedules.example.json
	COPYFILE_DISABLE=1 tar --no-xattrs --no-mac-metadata -C dist -czf dist/pi-musicbox-arm64.tar.gz pi-musicbox
	@echo dist/pi-musicbox-arm64.tar.gz

clean:
	rm -rf dist web/dist web/node_modules
