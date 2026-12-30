package model

import (
	"strings"

	"golang.org/x/mod/module"
)

// gopkgInPrefix is the prefix of the paths where the major version is separated
// by a dot, such as gopkg.in/yaml.v3.
const gopkgInPrefix = "gopkg.in/"

// Module represents a module.
type Module struct {
	Path    string  `json:"path"`
	Version Version `json:"version"`
}

// NewModule creates a new module from a module path and version.
func NewModule(path string, version Version) Module {
	return Module{
		Path:    path,
		Version: version,
	}
}

// NewLatestModule creates a new module with the given path and version "latest".
func NewLatestModule(path string) Module {
	return NewModule(path, NewLatestVersion())
}

// IsValid checks if the module is valid. A module is valid if it has a
// non-empty path and a valid version.
func (m Module) IsValid() bool {
	return strings.TrimSpace(m.Path) != "" && m.Version.IsValid()
}

// NextMajorModule returns the next major module. It returns the latest module
// with the base module path and the next major version. The major version comes
// from the path, or from the version if the path has none.
func (m Module) NextMajorModule() Module {
	base, pathMajor, _ := module.SplitPathVersion(m.Path)

	major := m.Version
	if pathMajor != "" {
		major = Version(pathMajor[1:])
	}

	separator := "/"
	if strings.HasPrefix(m.Path, gopkgInPrefix) {
		separator = "."
	}

	return NewLatestModule(base + separator + major.NextMajorVersion().String())
}

// String returns the string representation of the module.
func (m Module) String() string {
	return m.Path + "@" + m.Version.String()
}
