GO ?= go
DEMO_OUT ?= $(CURDIR)/.demo

.PHONY: check fmt-check vet test race bench cross example wintest app app-test winapptest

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
app:
	cd cmd/sona && CGO_ENABLED=0 GOOS=windows $(GO) build -trimpath -ldflags=-H=windowsgui -o ../../bin/sona.exe .

## app-test: vet the app for Windows and run its platform-neutral tests here
app-test:
	cd cmd/sona && $(GO) vet . && GOOS=windows $(GO) vet . && $(GO) test -count=1 .

## winapptest: run the app's tests on the Windows host (from WSL)
winapptest:
	scripts/wintest.sh ./cmd/sona -test.v
