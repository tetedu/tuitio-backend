// Package buildinfo holds the build version and commit SHA for this binary.
// Both values are set at build time with -ldflags "-X .../buildinfo.Version=...
// -X .../buildinfo.Commit=..." so a running deployment can report its exact
// build from /healthz and /readyz.
package buildinfo

// Version and Commit are overridden at link time. The defaults make a local
// `go run` or `go test` build identifiable as an unversioned dev build.
var (
	Version = "dev"
	Commit  = "unknown"
)
