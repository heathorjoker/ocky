module github.com/heathorjoker/ocky

go 1.22.2

// Go 1.22.2 makes programs that use the network crash on recent macOS
// ("missing LC_UUID load command"). 1.23 fixed it; the go command switches to
// this version by itself.
toolchain go1.23.10
