module github.com/lupppig/sona/android/mobile

go 1.26.0

require github.com/lupppig/sona v0.0.0

require (
	golang.org/x/mobile v0.0.0-20261202152028-1141fba19917 // indirect
	golang.org/x/mod v0.43.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/tools v0.53.0 // indirect
)

// The engine, from this repository.
replace github.com/lupppig/sona => ../..

tool (
	golang.org/x/mobile/cmd/gobind
	golang.org/x/mobile/cmd/gomobile
)
