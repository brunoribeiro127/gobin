package manager

import (
	"errors"
	"fmt"
)

var (
	// ErrBinaryAlreadyManaged is returned when a binary is already managed.
	ErrBinaryAlreadyManaged = errors.New("binary already managed")

	// ErrBinaryPinned is returned when a binary cannot be pruned because a Go
	// binary directory has a link to it.
	ErrBinaryPinned = errors.New("binary is pinned")

	// ErrCommitNotAvailable is returned when the commit of a local build cannot be
	// downloaded. Go does not tell apart a missing commit from a missing network.
	ErrCommitNotAvailable = errors.New("commit not pushed, or no network to check it")

	// ErrLocalBuild is returned when a binary cannot be built again because it was
	// built from local source code.
	ErrLocalBuild = errors.New("binary built from local source code")

	// ErrNotSinglePackage is returned when a package pattern, such as "./...",
	// does not build exactly one binary.
	ErrNotSinglePackage = errors.New("the package must build exactly one binary: install each one by its own path")
)

// NameTakenError is returned when a binary name is already used by a binary from
// another package.
type NameTakenError struct {
	// Name is the binary name.
	Name string
	// Package is the path of the other package. It is empty if the file is not a
	// Go binary.
	Package string
}

// Error returns the error message.
func (e *NameTakenError) Error() string {
	if e.Package == "" {
		return fmt.Sprintf("name %q is already used by a file that is not a Go binary", e.Name)
	}

	return fmt.Sprintf("name %q is already used by %s", e.Name, e.Package)
}

// LinkConflictError is returned when two binaries installed together need the
// same link.
type LinkConflictError struct {
	// Link is the name of the link.
	Link string
}

// Error returns the error message.
func (e *LinkConflictError) Error() string {
	return fmt.Sprintf("more than one version would be linked as %q", e.Link)
}
