BINARY_NAME := skillshare-dl
GUI_NAME    := skillshare-dl-gui
BUILD_DIR   := dist
VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
# The license server and its public key (see license-server/README.md). They
# are read from the environment too. A build without them can't be activated.
LICENSE_SERVER_URL ?=
LICENSE_PUBLIC_KEY ?=
LICENSE_PKG := github.com/hossanatito/skillshare-offline/internal/license
LDFLAGS     := -s -w -X main.version=$(VERSION) -X $(LICENSE_PKG).ServerURL=$(LICENSE_SERVER_URL) -X $(LICENSE_PKG).PublicKey=$(LICENSE_PUBLIC_KEY)

# Target platform for `make dist-one` (defaults to this machine).
GOOS   ?= $(shell go env GOOS)
GOARCH ?= $(shell go env GOARCH)
EXT    := $(if $(filter windows,$(GOOS)),.exe,)

.PHONY: all build test vet fmt-check check clean build-all dist-one gui-dev gui-build

all: check build

# Build for this machine as ./skillshare-dl
build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY_NAME)$(EXT) .

test:
	go test -race ./...

vet:
	go vet ./...

fmt-check:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "Files need gofmt:"; echo "$$out"; exit 1; fi

check: fmt-check vet test

# One release binary: dist/skillshare-dl-<os>-<arch>[.exe]
dist-one:
	mkdir -p $(BUILD_DIR)
	CGO_ENABLED=0 GOOS=$(GOOS) GOARCH=$(GOARCH) go build -trimpath -ldflags "$(LDFLAGS)" \
		-o $(BUILD_DIR)/$(BINARY_NAME)-$(GOOS)-$(GOARCH)$(EXT) .

# All release binaries
build-all:
	$(MAKE) dist-one GOOS=linux GOARCH=amd64
	$(MAKE) dist-one GOOS=linux GOARCH=arm64
	$(MAKE) dist-one GOOS=darwin GOARCH=amd64
	$(MAKE) dist-one GOOS=darwin GOARCH=arm64
	$(MAKE) dist-one GOOS=windows GOARCH=amd64

# The Windows desktop app is built with the Wails CLI, on Windows:
#   go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
# The page needs Node; its packages are installed on the first build.

# Runs the desktop app with the page reloading as it is edited
gui-dev:
	cd gui && wails3 dev

# dist/skillshare-dl-gui-windows-amd64.exe, with VERSION stamped in
gui-build:
	cd gui && wails3 task build VERSION=$(VERSION) LICENSE_SERVER_URL=$(LICENSE_SERVER_URL) LICENSE_PUBLIC_KEY=$(LICENSE_PUBLIC_KEY)
	mkdir -p $(BUILD_DIR)
	cp gui/bin/$(GUI_NAME).exe $(BUILD_DIR)/$(GUI_NAME)-windows-amd64.exe

clean:
	rm -rf $(BUILD_DIR) gui/bin
