BINARY  := codevim
PKG     := ./cmd/codevim
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.1.0-dev)
LDFLAGS := -s -w -X codevim/internal/app.Version=$(VERSION)
DIST    := dist
TARGETS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64 freebsd/amd64

.PHONY: all build install test test-short race vet fmt check bench dist site clean

all: check build

build:
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o $(BINARY) $(PKG)

install:
	CGO_ENABLED=0 go install -trimpath -ldflags '$(LDFLAGS)' $(PKG)

test:
	go test ./...

# Skips the end-to-end tests that build the binary and run it in a PTY.
test-short:
	go test -short ./...

race:
	go test -race ./...

vet:
	go vet ./...

fmt:
	gofmt -w cmd internal

# What CI should run.
check: vet race
	@test -z "$$(gofmt -l cmd internal)" || (echo "gofmt needed:"; gofmt -l cmd internal; exit 1)

bench:
	go test -run '^$$' -bench . -benchmem ./...

# Cross-compiled release archives in ./dist.
dist: clean
	@mkdir -p $(DIST)
	@for t in $(TARGETS); do \
		os=$${t%/*}; arch=$${t#*/}; ext=; [ $$os = windows ] && ext=.exe; \
		name=$(BINARY)_$(VERSION)_$${os}_$${arch}; \
		echo "building $$name"; \
		mkdir -p $(DIST)/$$name; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags '$(LDFLAGS)' -o $(DIST)/$$name/$(BINARY)$$ext $(PKG) || exit 1; \
		cp README.md LICENSE $(DIST)/$$name/ 2>/dev/null || true; \
		if [ $$os = windows ]; then (cd $(DIST) && zip -qr $$name.zip $$name); \
		else tar -C $(DIST) -czf $(DIST)/$$name.tar.gz $$name; fi; \
		rm -rf $(DIST)/$$name; \
	done
	@cd $(DIST) && (shasum -a 256 * 2>/dev/null || sha256sum *) > checksums.txt
	@ls -1 $(DIST)

# The website (https://afraprg.github.io/codevim/) in ./dist/site: site/ plus
# the README's screenshot and the icon. .github/workflows/pages.yml publishes it.
site:
	@rm -rf $(DIST)/site
	@mkdir -p $(DIST)/site/images
	@cp site/* $(DIST)/site/
	@cp docs/images/hero.png docs/images/icon.svg $(DIST)/site/images/
	@touch $(DIST)/site/.nojekyll
	@echo "$(DIST)/site is ready: python3 -m http.server --directory $(DIST)/site"

clean:
	rm -rf $(DIST) $(BINARY) $(BINARY).exe
