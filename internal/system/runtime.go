package system

import "runtime"

// OSWindows is the name of the Windows operating system.
const OSWindows = "windows"

// Runtime is the interface for the runtime.
type Runtime interface {
	// OS returns the operating system.
	OS() string
	// Platform returns the platform in the format "os/arch".
	Platform() string
	// Version returns the version of the installed Go.
	Version() string
}

// rt is the default implementation of the Runtime interface.
type rt struct {
	goVersion string
}

// NewRuntime creates a new runtime, with the version of the installed Go.
func NewRuntime(goVersion string) Runtime {
	return &rt{goVersion: goVersion}
}

// OS returns the operating system.
func (r *rt) OS() string {
	return runtime.GOOS
}

// Platform returns the platform in the format "os/arch".
func (r *rt) Platform() string {
	return runtime.GOOS + "/" + runtime.GOARCH
}

// Version returns the version of the installed Go.
func (r *rt) Version() string {
	return r.goVersion
}
