package system

import (
	"context"
	"fmt"
)

// Resource is the interface for handling resources.
type Resource interface {
	// Open opens a resource using the default system tools.
	Open(ctx context.Context, resource string) error
}

// resource is the default implementation of the Resource interface.
type resource struct {
	exec    Exec
	runtime Runtime
}

// NewResource creates a new Resource.
func NewResource(
	exec Exec,
	runtime Runtime,
) Resource {
	return &resource{
		exec:    exec,
		runtime: runtime,
	}
}

// Open opens a resource using the default system tools. It returns an
// error if the resource cannot be opened or the platform is not supported.
func (r *resource) Open(ctx context.Context, resource string) error {
	var cmd ExecOutput
	runtimeOS := r.runtime.OS()
	switch runtimeOS {
	case "darwin":
		cmd = r.exec.Output(ctx, "open", resource)
	case "linux":
		cmd = r.exec.Output(ctx, "xdg-open", resource)
	case OSWindows:
		// "cmd /c start" would run what follows an "&" in the resource.
		cmd = r.exec.Output(ctx, "rundll32", "url.dll,FileProtocolHandler", resource)
	default:
		return fmt.Errorf("unsupported platform: %s", runtimeOS)
	}

	_, err := cmd.Output()

	return err
}
