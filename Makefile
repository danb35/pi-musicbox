# Build pi-musicbox for the Pi Zero 2 W (64-bit Raspberry Pi OS Lite):
#   make deb     → dist/musicbox_<version>_arm64.deb
# Install it on the Pi with:  sudo apt install ./musicbox_<version>_arm64.deb
#
# The web UI is built with Node in Docker, and the .deb with dpkg-deb in a
# Debian container, so only Go and Docker are needed. With Node installed
# locally: make NPM=npm
#
# Dev builds are versioned <VERSION>+git<sha>; RELEASE=1 uses VERSION alone.

VERSION    := $(shell cat VERSION)
ifndef RELEASE
VERSION    := $(VERSION)+git$(shell git rev-parse --short HEAD)
endif
GOFLAGS    := -trimpath -ldflags=-s
NODE_IMAGE := node:24.22.3-alpine
DEB_IMAGE  := debian@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
NPM        ?= docker run --rm -v $(CURDIR)/web:/app -w /app $(NODE_IMAGE) npm

.PHONY: test web bin deb clean

test:
	go vet ./...
	go test -race ./...

web:
	cd web && $(NPM) ci --no-audit --no-fund
	cd web && $(NPM) run check
	cd web && $(NPM) run build

bin:
	mkdir -p dist/bin
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build $(GOFLAGS) -o dist/bin/ ./cmd/musicboxd ./cmd/musicbox-schedule ./cmd/musicbox-helper

deb: test web bin
	docker run --rm -v $(CURDIR):/src -w /src $(DEB_IMAGE) \
		sh packaging/build-deb.sh "$(VERSION)" dist/bin web/dist dist
	@ls -l dist/*.deb

clean:
	rm -rf dist web/dist web/node_modules
