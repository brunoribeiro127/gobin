package manager

import "errors"

var (
	// ErrBinaryAlreadyManaged is returned when a binary is already managed.
	ErrBinaryAlreadyManaged = errors.New("binary already managed")

	// ErrLocalBuild is returned when a binary cannot be rebuilt because it was
	// built from local source code.
	ErrLocalBuild = errors.New("binary built from local source code")
)
