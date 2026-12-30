package model

import (
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/mod/module"
)

// BinaryInfo represents the information for a binary.
type BinaryInfo struct {
	Binary         Binary
	FullPath       string
	InstallPath    string
	PackagePath    string
	Module         Module
	ModuleSum      string
	GoVersion      string
	CommitRevision string
	CommitTime     string
	OS             string
	Arch           string
	Feature        string
	EnvVars        []string

	IsManaged bool
	IsPinned  bool
}

// GetPin returns the name that the binary was installed with, and the kind and
// version it is pinned to. A binary such as "tool-v2" is pinned only if its name
// without the version is "tool", because it can also be the name of the tool.
func (b BinaryInfo) GetPin() (string, Kind, Version) {
	name := NewPackage(b.PackagePath).GetBinaryName()
	if b.IsManaged {
		name = NewBinaryFromString(filepath.Base(b.InstallPath)).Name
	}

	suffix := pinSuffixRegexp.FindString(b.Binary.Name)
	if suffix == "" || b.Binary.Name != name+suffix {
		return b.Binary.Name, KindLatest, NewLatestVersion()
	}

	kind := KindMajor
	if strings.Contains(suffix, ".") {
		kind = KindMinor
	}

	return name, kind, NewVersion(suffix[1:])
}

// IsLocalBuild checks if the binary was built from local source code. There is
// no way to build it again from its module version.
func (b BinaryInfo) IsLocalBuild() bool {
	return b.ModuleSum == ""
}

// IsSameTool checks if two binaries are the same tool, in any major version. A
// package that moved to another path of its module, or to another module without
// changing its path, is still the same tool.
func (b BinaryInfo) IsSameTool(other BinaryInfo) bool {
	pkg, otherPkg := NewPackage(b.PackagePath), NewPackage(other.PackagePath)
	if pkg.IsSameTool(otherPkg) {
		return true
	}

	prefix, _, _ := module.SplitPathVersion(b.Module.Path)
	otherPrefix, _, _ := module.SplitPathVersion(other.Module.Path)

	return prefix == otherPrefix && pkg.GetBinaryName() == otherPkg.GetBinaryName()
}

// BinaryUpgradeInfo represents the upgrade information for a binary.
type BinaryUpgradeInfo struct {
	BinaryInfo

	LatestModule       Module
	IsUpgradeAvailable bool
}

// VersionChange returns the current and latest versions, to show to the user.
func (b BinaryUpgradeInfo) VersionChange() string {
	return fmt.Sprintf("%s → %s", b.Module.Version, b.LatestModule.Version)
}

// GetUpgradePackage returns the package for a binary upgrade, which has the same
// path inside the latest module.
func (b BinaryUpgradeInfo) GetUpgradePackage() Package {
	return NewPackageWithVersion(
		b.LatestModule.Path+strings.TrimPrefix(b.PackagePath, b.Module.Path),
		b.LatestModule.Version,
	)
}
