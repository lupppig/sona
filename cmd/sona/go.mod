module github.com/lupppig/sona/cmd/sona

go 1.25.0

require (
	gioui.org v0.10.3
	github.com/lupppig/sona v0.0.0-00010101000000-000000000000
	golang.org/x/sys v0.39.0
)

require (
	gioui.org/shader v1.0.9 // indirect
	github.com/go-text/typesetting v0.3.5 // indirect
	github.com/godbus/dbus/v5 v5.2.2 // indirect
	golang.org/x/exp/shiny v0.0.0-20250408133849-7e4ce0ab07d0 // indirect
	golang.org/x/image v0.41.0 // indirect
	golang.org/x/net v0.48.0 // indirect
	golang.org/x/text v0.37.0 // indirect
)

// The app is developed in the same repository as the engine and always
// builds against it. It is a separate module so that the engine's users
// don't inherit the UI toolkit's dependencies.
replace github.com/lupppig/sona => ../..
