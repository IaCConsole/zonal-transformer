// Package version exposes build version information.
package version

// Version is the build version. It is overridden at build time via:
//
//	-ldflags "-X github.com/IaCConsole/zonal-transformer/internal/version.Version=v0.1.0"
var Version = "dev"
