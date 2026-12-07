GO ?= go
DEMO_OUT ?= $(CURDIR)/.demo

.PHONY: check fmt-check vet test race bench cross example wintest

## check: everything CI should run
check: fmt-check vet race cross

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
