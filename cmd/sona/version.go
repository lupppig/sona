package main

// version identifies the build. Release builds set it with
// -ldflags "-X main.version=v0.1.0" (make app and make dist do); a plain
// go build reports "dev".
var version = "dev"
