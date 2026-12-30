package model

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/mod/semver"
)

var (
	// majorVersionRegexp matches the last part of a package path that Go does not
	// use as the binary name.
	majorVersionRegexp = regexp.MustCompile(`^v([2-9]|[1-9][0-9]+)$`)
	// gopkgInVersionRegexp matches the major version in a gopkg.in path.
	gopkgInVersionRegexp = regexp.MustCompile(`\.v[0-9]+(/|$)`)
)

// Package represents a package.
type Package struct {
	Path    string  `json:"package"`
	Version Version `json:"version"`
}

// NewPackage creates a new package from a package version string. If the
// package does not contain a version, it defaults to "latest".
func NewPackage(pkg string) Package {
	pkgPath, version := pkg, latestVersion

	if p, v, ok := splitNameVersion(pkg); ok {
		pkgPath, version = p, v
	}

	return Package{
		Path:    pkgPath,
		Version: NewVersion(version),
	}
}

// NewPackageWithVersion creates a new package with the given path and version.
func NewPackageWithVersion(pkgPath string, version Version) Package {
	return Package{
		Path:    pkgPath,
		Version: version,
	}
}

// BinaryName returns the name that Go gives to the binary of the package. It
// is the last part of the package path, or the previous one if the last part is
// a major version v2 or higher.
func (p Package) BinaryName() string {
	dir, name := path.Split(p.Path)
	if dir != "" && majorVersionRegexp.MatchString(name) {
		name = path.Base(dir)
	}

	return name
}

// LinkName returns the name of the link that installing the package creates
// for the given binary name and pin kind. It returns false if the version query
// is not specific enough to know it before the installation.
func (p Package) LinkName(name string, kind Kind) (string, bool) {
	query := p.Version.String()
	isKnown := kind == KindLatest ||
		semver.IsValid(query) && (kind == KindMajor || strings.Contains(query, "."))
	if !isKnown {
		return "", false
	}

	return NewBinary(name, p.Version, "").TargetBinName(kind), true
}

// IsSameTool checks if two packages are the same tool, possibly in different
// major versions, which have different paths.
func (p Package) IsSameTool(other Package) bool {
	return trimMajorVersions(p.Path) == trimMajorVersions(other.Path)
}

// IsValid checks if the package is valid. A package is valid if it has a path
// and a version. The version can also be a branch, a tag, or a commit, which only
// Go can check.
func (p Package) IsValid() bool {
	return strings.TrimSpace(p.Path) != "" && !strings.Contains(p.Path, "@") && p.Version != ""
}

// String returns the string representation of the package.
func (p Package) String() string {
	return p.Path + "@" + p.Version.String()
}

// trimMajorVersions removes the major versions from a package path.
func trimMajorVersions(pkgPath string) string {
	parts := strings.Split(pkgPath, "/")
	parts = slices.DeleteFunc(parts, func(part string) bool {
		return semver.Major(part) == part && part != ""
	})

	pkgPath = strings.Join(parts, "/")
	if strings.HasPrefix(pkgPath, gopkgInPrefix) {
		pkgPath = gopkgInVersionRegexp.ReplaceAllString(pkgPath, "$1")
	}

	return pkgPath
}
