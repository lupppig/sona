GO ?= go
DEMO_OUT ?= $(CURDIR)/.demo
# VERSION is stamped into the app; release builds pass the tag.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
APP_LDFLAGS = -H=windowsgui -X main.version=$(VERSION)

.PHONY: check fmt-check vet test race bench cross example wintest app app-test winapptest dist app-resources logo extension extension-test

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
	cd cmd/sona && $(GO) run ./internal/genres -version '$(VERSION)'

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

## dist: build release executables for amd64 and arm64 into dist/, with checksums
dist: app-resources
	rm -rf dist && mkdir -p dist
	cd cmd/sona && for arch in amd64 arm64; do \
		CGO_ENABLED=0 GOOS=windows GOARCH=$$arch $(GO) build -trimpath -ldflags='$(APP_LDFLAGS)' \
			-o ../../dist/sona-$(VERSION)-windows-$$arch.exe . || exit 1; \
	done
	cd dist && sha256sum *.exe > SHA256SUMS

## winapptest: run the app's tests on the Windows host (from WSL)
winapptest:
	scripts/wintest.sh ./cmd/sona -test.v
