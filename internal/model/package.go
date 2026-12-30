package model

import (
	"slices"
	"strings"

	"golang.org/x/mod/semver"
)

// Package represents a package.
type Package struct {
	Path    string
	Version Version
}

// NewPackage creates a new package from a package version string. If the
// package does not contain a version, it defaults to "latest".
func NewPackage(pkg string) Package {
	path, version := pkg, latestVersion

	if p, v, ok := splitNameVersion(pkg); ok {
		path, version = p, v
	}

	return Package{
		Path:    path,
		Version: NewVersion(version),
	}
}

// NewPackageWithVersion creates a new package with the given path and version.
func NewPackageWithVersion(path string, version Version) Package {
	return Package{
		Path:    path,
		Version: version,
	}
}

// GetBinaryName returns the binary name of the package. It returns the last
// part of the package path, unless the last part is a major version. In that
// case, it returns the previous part of the path.
func (p Package) GetBinaryName() string {
	parts := strings.Split(p.Path, "/")
	binName := parts[len(parts)-1]
	if semver.Major(binName) != "" {
		binName = parts[len(parts)-2]
	}

	return binName
}

// GetLinkName returns the name of the link that installing the package creates
// for the given binary name and pin kind. It returns false if the version query
// is not specific enough to know it before the installation.
func (p Package) GetLinkName(name string, kind Kind) (string, bool) {
	query := p.Version.String()
	isKnown := kind == KindLatest ||
		!p.Version.IsLatest() && (kind == KindMajor || strings.Contains(query, "."))
	if !isKnown {
		return "", false
	}

	return NewBinary(name, p.Version, "").GetTargetBinName(kind), true
}

// IsSameTool checks if two packages are the same tool, possibly in different
// major versions, which have different paths.
func (p Package) IsSameTool(other Package) bool {
	return trimMajorVersions(p.Path) == trimMajorVersions(other.Path)
}

// IsValid checks if the package is valid. A package is valid if it has a
// non-empty path and a valid version.
func (p Package) IsValid() bool {
	return strings.TrimSpace(p.Path) != "" && p.Version.IsValid()
}

// String returns the string representation of the package.
func (p Package) String() string {
	return p.Path + "@" + p.Version.String()
}

// trimMajorVersions removes the major version elements from a package path.
func trimMajorVersions(path string) string {
	parts := strings.Split(path, "/")
	parts = slices.DeleteFunc(parts, func(part string) bool {
		return semver.Major(part) == part && part != ""
	})

	return strings.Join(parts, "/")
}
