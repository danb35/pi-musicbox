# Build a Phase 1 release for the Pi Zero 2 W (64-bit Pi OS Lite):
#   make dist   → dist/pi-musicbox-arm64.tar.gz
# Copy it to the Pi, unpack, and run: sudo ./pi-musicbox/install-pi.sh

GOFLAGS := -trimpath -ldflags=-s
OUT     := dist/pi-musicbox

.PHONY: test dist clean

test:
	go vet ./...
	go test -race ./...

dist: test
	rm -rf $(OUT)
	mkdir -p $(OUT)/bin
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build $(GOFLAGS) -o $(OUT)/bin/ ./cmd/musicboxd ./cmd/musicbox-schedule
	cp -R packaging $(OUT)/
	mv $(OUT)/packaging/install-pi.sh $(OUT)/
	cp cmd/musicbox-schedule/example.json $(OUT)/schedules.example.json
	COPYFILE_DISABLE=1 tar --no-xattrs --no-mac-metadata -C dist -czf dist/pi-musicbox-arm64.tar.gz pi-musicbox
	@echo dist/pi-musicbox-arm64.tar.gz

clean:
	rm -rf dist
