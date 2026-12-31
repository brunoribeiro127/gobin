package model

import (
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/mod/module"
)

// BinaryInfo represents the information for a binary. Commands print it as JSON,
// so scripts depend on the names of its fields.
type BinaryInfo struct {
	Binary

	FullPath       string   `json:"path"`
	InstallPath    string   `json:"installPath"`
	IsManaged      bool     `json:"managed"`
	IsPinned       bool     `json:"pinned"`
	PinnedVersion  Version  `json:"pinnedVersion,omitempty"`
	Size           int64    `json:"size,omitempty"`
	PackagePath    string   `json:"package"`
	Module         Module   `json:"module"`
	ModuleSum      string   `json:"moduleSum,omitempty"`
	CommitRevision string   `json:"commit,omitempty"`
	CommitTime     string   `json:"commitTime,omitempty"`
	GoVersion      string   `json:"goVersion"`
	OS             string   `json:"os"`
	Arch           string   `json:"arch"`
	Feature        string   `json:"feature,omitempty"`
	EnvVars        []string `json:"envVars,omitempty"`

	// HasReplacedModules is true if any dependency was replaced, or comes from a
	// workspace. The same version of the module does not build the same binary.
	HasReplacedModules bool `json:"-"`
	// Tags holds the build tags.
	Tags Tags `json:"-"`
}

// Pin returns the name that the binary was installed with, and the kind and
// version it is pinned to. A binary such as "tool-v2" is pinned only if its name
// without the version is "tool", because it can also be the name of the tool.
func (b BinaryInfo) Pin() (string, Kind, Version) {
	name := NewPackage(b.PackagePath).BinaryName()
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

// IsLocalBuild checks if the binary was built from local source code.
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

	return prefix == otherPrefix && pkg.BinaryName() == otherPkg.BinaryName()
}

// BinaryUpgradeInfo represents the upgrade information for a binary.
type BinaryUpgradeInfo struct {
	BinaryInfo

	LatestModule       Module `json:"latestModule"`
	IsUpgradeAvailable bool   `json:"-"`
}

// VersionChange returns the current and latest versions, to show to the user.
func (b BinaryUpgradeInfo) VersionChange() string {
	return fmt.Sprintf("%s → %s", b.Module.Version, b.LatestModule.Version)
}

// UpgradePackage returns the package for a binary upgrade, which has the same
// path inside the latest module.
func (b BinaryUpgradeInfo) UpgradePackage() Package {
	return NewPackageWithVersion(
		b.LatestModule.Path+strings.TrimPrefix(b.PackagePath, b.Module.Path),
		b.LatestModule.Version,
	)
}
