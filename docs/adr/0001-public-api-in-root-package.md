# ADR 0001: Public API lives in the module root package

Status: accepted (Stage 1)

## Context

The initial plan placed the SDK in `pkg/sdk`. A goal of the project is that
developers can add Sona to an existing program with minimal friction.

## Decision

The SDK is package `sona` at the module root (`github.com/lupppig/sona`).
Implementation details go under `internal/`. In addition:

- The core depends only on the standard library.
- The core builds with `CGO_ENABLED=0`. Native code for platform backends will
  be isolated behind build tags or in separate packages.
- The module declares `go 1.22`, so embedding projects aren't forced to
  upgrade their toolchain.
- There is no global state. Multiple engines can coexist, and logging goes
  through an injected `*slog.Logger`.

## Consequences

- Call sites read naturally (`sona.New`, `sona.StreamConfig`) instead of
  `sdk.New` or an import alias.
- Control-plane code lives in the public package. Exported identifiers are
  therefore deliberate API, and unexported ones can change freely.
- Until v1.0.0, the API may change between minor versions. Changes will be
  noted in release notes.
