GO ?= go
DEMO_OUT ?= $(CURDIR)/.demo
# VERSION is stamped into the app; release builds pass the tag.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
APP_LDFLAGS = -H=windowsgui -X main.version=$(VERSION)

.PHONY: check fmt-check vet test race bench cross example wintest app app-test winapptest dist app-resources logo extension extension-test msi dist-exe dev-install android-spike

## check: everything CI should run
check: fmt-check vet race cross app-test

fmt-check:
	@unformatted=$$(gofmt -l .); \
	if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi

# Windows-only code is vetted from any host as well.
vet:
	$(GO) vet ./...
	GOOS=windows $(GO) vet ./...

test:
	$(GO) test ./...

race:
	$(GO) test -race -count=1 ./...

bench:
	$(GO) test -run '^$$' -bench . -benchmem ./...

## cross: make sure the platform-independent code builds for every desktop target
cross:
	GOOS=windows GOARCH=amd64 $(GO) build ./...
	GOOS=windows GOARCH=arm64 $(GO) build ./...
	GOOS=darwin  GOARCH=arm64 $(GO) build ./...
	GOOS=linux   GOARCH=amd64 $(GO) build ./...

example:
	@mkdir -p $(DEMO_OUT)
	$(GO) run ./examples/offline-mix -out $(DEMO_OUT)

## wintest: run the Windows hardware tests on the host (from WSL; plays a short tone)
wintest:
	scripts/wintest.sh ./platform/wasapi -test.v

# The desktop app is a separate module (cmd/sona) so the engine stays free
# of UI dependencies; these targets build and test it.

## app: build the Windows desktop app into bin/sona.exe
app: app-resources
	cd cmd/sona && CGO_ENABLED=0 GOOS=windows $(GO) build -trimpath -ldflags='$(APP_LDFLAGS)' -o ../../bin/sona.exe .

## app-test: vet the app for Windows and run its platform-neutral tests here
app-test:
	cd cmd/sona && $(GO) vet ./... && GOOS=windows $(GO) vet ./... && $(GO) test -count=1 ./...

# app-resources: the icon and version information linked into sona.exe
# (cmd/sona/rsrc_windows_*.syso, generated, not committed)
app-resources:
	mkdir -p bin
	cd cmd/sona && $(GO) run ./internal/genres -version '$(VERSION)' -ico ../../bin/sona.ico

## logo: redraw docs/logo.png from the logo's definition in cmd/sona/internal/logo
logo:
	cd cmd/sona && $(GO) run ./internal/genres -version '$(VERSION)' -png ../../docs/logo.png
	cp docs/logo.png browser/chromium/icon.png

## extension-test: syntax-check the browser extension and run its tests (needs Node 22+)
extension-test:
	cd browser/chromium && for f in *.js lib/*.js; do node --check "$$f" || exit 1; done && node --test lib/*.test.js

## extension: copy the browser extension to a Windows folder to load unpacked (from WSL)
extension:
	@dir=$$(wslpath "$$(cmd.exe /c 'echo %LOCALAPPDATA%' 2>/dev/null | tr -d '\r')")/sona-dev/extension; \
	rm -rf "$$dir" && mkdir -p "$$dir" && cp -r browser/chromium/. "$$dir"/ && \
	printf 'Load unpacked from: %s\n' "$$(wslpath -w "$$dir")"

## dev-install: build the app, replace and restart the copy in %LOCALAPPDATA%\sona-dev, and copy the extension (from WSL)
dev-install: app
	scripts/dev-install.sh

## android-spike: build the Android spike, install it on the USB-connected phone, start it and show its log (from WSL)
android-spike:
	scripts/android-spike.sh

## dist: build release executables for amd64 and arm64 and the installer into dist/, with checksums
dist:
	rm -rf dist
	$(MAKE) dist-exe
	$(MAKE) msi
	cd dist && sha256sum *.exe *.msi > SHA256SUMS

ARCHES ?= amd64 arm64
dist-exe: app-resources
	mkdir -p dist
	cd cmd/sona && for arch in $(ARCHES); do \
		CGO_ENABLED=0 GOOS=windows GOARCH=$$arch $(GO) build -trimpath -ldflags='$(APP_LDFLAGS)' \
			-o ../../dist/sona-$(VERSION)-windows-$$arch.exe . || exit 1; \
	done

# MSI_VERSION is VERSION as Windows Installer needs it: three numbers.
# Builds that aren't exactly a release tag get 0.0.0, so that they never
# look newer than, or the same as, a release.
MSI_VERSION = $(or $(shell echo '$(VERSION)' | sed -n 's/^v\{0,1\}\([0-9]\{1,\}\.[0-9]\{1,\}\.[0-9]\{1,\}\)$$/\1/p'),0.0.0)

## msi: build the per-user Windows installer (amd64) into dist/; needs wixl (msitools)
msi: app-resources
	@command -v wixl >/dev/null || { echo "msi: wixl not found; install msitools (apt install wixl)" >&2; exit 1; }
	test -f dist/sona-$(VERSION)-windows-amd64.exe || $(MAKE) dist-exe ARCHES=amd64
	wixl -a x64 -D Version=$(MSI_VERSION) -D Exe=dist/sona-$(VERSION)-windows-amd64.exe -D License=LICENSE -D Icon=bin/sona.ico \
		-o dist/sona-$(VERSION)-windows-amd64.msi packaging/windows/sona.wxs

## winapptest: run the app's tests on the Windows host (from WSL)
winapptest:
	scripts/wintest.sh ./cmd/sona -test.v
