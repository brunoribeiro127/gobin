package model

import (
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

// GetUpgradePackage returns the package for a binary upgrade. If the latest
// version is a major version v2 or higher, it adjusts the package path to
// include the major version, following the Go module versioning rules.
func (b BinaryUpgradeInfo) GetUpgradePackage() Package {
	baseModule := b.LatestModule.GetBaseModule()
	packageSuffix := strings.TrimPrefix(b.PackagePath, b.Module.Path)

	pkg := baseModule + packageSuffix
	if major := b.LatestModule.Version.Major(); major != "v0" && major != "v1" {
		pkg = baseModule + "/" + major + packageSuffix
	}

	return Package{
		Path:    pkg,
		Version: b.LatestModule.Version,
	}
}
