package manager

import (
	"context"
	"debug/buildinfo"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"golang.org/x/mod/module"

	"github.com/brunoribeiro127/gobin/internal/model"
	"github.com/brunoribeiro127/gobin/internal/state"
	"github.com/brunoribeiro127/gobin/internal/system"
	"github.com/brunoribeiro127/gobin/internal/toolchain"
)

const (
	// GOARCHEnvVar is the environment variable for the Go runtime architecture.
	GOARCHEnvVar = "GOARCH"
	// GOOSEnvVar is the environment variable for the Go runtime operating
	// system.
	GOOSEnvVar = "GOOS"
)

// BinaryManager is an interface for a binary manager.
type BinaryManager interface {
	// DiagnoseBinary diagnoses issues in a binary.
	DiagnoseBinary(
		ctx context.Context,
		path string,
	) (model.BinaryDiagnostic, error)
	// GetAllBinaryInfos gets all binary infos.
	GetAllBinaryInfos(
		managed bool,
	) ([]model.BinaryInfo, error)
	// GetBinaryInfo gets the binary info for a given path.
	GetBinaryInfo(
		path string,
	) (model.BinaryInfo, error)
	// GetBinaryRepository gets the repository URL for a given binary.
	GetBinaryRepository(
		ctx context.Context,
		bin model.Binary,
	) (string, error)
	// GetBinaryUpgradeInfo gets the upgrade information for a given binary.
	GetBinaryUpgradeInfo(
		ctx context.Context,
		info model.BinaryInfo,
		checkMajor bool,
	) (model.BinaryUpgradeInfo, error)
	// GetPrunablePaths gets the paths of the managed binaries that match the given
	// one and are not pinned.
	GetPrunablePaths(
		bin model.Binary,
	) ([]string, error)
	// InstallPackage installs a package and returns the installed binary. It
	// calls onProgress with each step.
	InstallPackage(
		ctx context.Context,
		pkg model.Package,
		name string,
		kind model.Kind,
		onProgress func(status string),
	) (model.Binary, error)
	// MigrateBinary migrates a binary to be managed internally, and returns the
	// managed binary. If dryRun is true, it only checks that it can be migrated.
	MigrateBinary(
		path string,
		dryRun bool,
	) (model.Binary, error)
	// PinBinary pins a binary to the Go binary directory with the given kind, and
	// returns the pinned binary.
	PinBinary(
		bin model.Binary,
		kind model.Kind,
	) (model.Binary, error)
	// PruneBinary prunes a binary from the internal binary directory.
	PruneBinary(
		path string,
	) error
	// RebuildBinary builds the installed version of a binary again, and returns
	// the binary. It calls onProgress with each step.
	RebuildBinary(
		ctx context.Context,
		binFullPath string,
		onProgress func(status string),
	) (model.Binary, error)
	// UninstallBinary uninstalls a binary, and returns the managed binary that is
	// kept, if any.
	UninstallBinary(
		bin model.Binary,
	) (model.Binary, error)
	// UpgradeBinary upgrades a binary, and returns the old and new versions. It
	// calls onProgress with each step.
	UpgradeBinary(
		ctx context.Context,
		binFullPath string,
		majorUpgrade bool,
		onProgress func(status string),
	) (model.BinaryUpgradeInfo, error)
}

// GoBinaryManager is a manager for Go binaries.
type GoBinaryManager struct {
	fs        system.FileSystem
	runtime   system.Runtime
	toolchain toolchain.Toolchain
	workspace system.Workspace
	state     *state.Store

	// installed holds the managed binary behind each link created by
	// InstallPackage.
	installed sync.Map
}

// NewGoBinaryManager creates a new GoBinaryManager.
func NewGoBinaryManager(
	fs system.FileSystem,
	runtime system.Runtime,
	toolchain toolchain.Toolchain,
	workspace system.Workspace,
	state *state.Store,
) *GoBinaryManager {
	return &GoBinaryManager{
		fs:        fs,
		runtime:   runtime,
		toolchain: toolchain,
		workspace: workspace,
		state:     state,
	}
}

// DiagnoseBinary diagnoses a binary leveraging the toolchain. It returns the
// diagnostic results, or an error if the binary cannot be diagnosed (e.g. the
// binary is not a Go binary or the build info cannot be read). If only some
// checks fail, such as the ones that need the network, the results include them.
func (m *GoBinaryManager) DiagnoseBinary(
	ctx context.Context,
	path string,
) (model.BinaryDiagnostic, error) {
	binaryName := filepath.Base(path)
	diagnostic := model.BinaryDiagnostic{
		Name: binaryName,
	}

	buildInfo, err := m.toolchain.GetBuildInfo(path)
	if err != nil {
		if errors.Is(err, toolchain.ErrBinaryBuiltWithoutGoModules) {
			diagnostic.NotBuiltWithGoModules = true
			return diagnostic, nil
		}

		return model.BinaryDiagnostic{}, err
	}

	binPlatform := getBinaryPlatform(buildInfo)
	runtimePlatform := m.runtime.Platform()
	diagnostic.Version = buildInfo.Main.Version
	diagnostic.IsPseudoVersion = module.IsPseudoVersion(buildInfo.Main.Version)
	diagnostic.IsOrphaned = buildInfo.Main.Sum == ""
	diagnostic.GoVersion.Actual = buildInfo.GoVersion
	diagnostic.GoVersion.Expected = m.runtime.Version()
	diagnostic.Platform.Actual = binPlatform
	diagnostic.Platform.Expected = runtimePlatform

	locations := m.fs.LocateBinaryInPath(binaryName)
	if len(locations) > 1 {
		diagnostic.DuplicatesInPath = locations
	}
	diagnostic.NotInPath = len(locations) == 0

	diagnostic.IsNotManaged = !m.isManaged(path)

	if buildInfo.Main.Sum != "" {
		modInfo, modErr := m.toolchain.GetModuleInfo(
			ctx, model.NewModule(buildInfo.Main.Path, model.NewVersion(buildInfo.Main.Version)),
		)
		if modErr != nil {
			diagnostic.FailedChecks = append(
				diagnostic.FailedChecks, fmt.Errorf("could not check retractions and deprecations: %w", modErr),
			)
		}

		diagnostic.Retracted = modInfo.Retracted
		diagnostic.Deprecated = modInfo.Deprecated
	}

	diagnostic.Vulnerabilities, err = m.toolchain.VulnCheck(ctx, path)
	if err != nil {
		diagnostic.FailedChecks = append(
			diagnostic.FailedChecks, fmt.Errorf("could not check vulnerabilities: %w", err),
		)
	}

	return diagnostic, ctx.Err()
}

// GetAllBinaryInfos gets all binary infos in the Go binary directory or managed
// binaries only if managed is true. It returns a list of binary infos, or an
// error if the binary directory cannot be determined or listed. It skips
// silently failures to get the binary info.
func (m *GoBinaryManager) GetAllBinaryInfos(managed bool) ([]model.BinaryInfo, error) {
	path := m.workspace.GetGoBinPath()
	if managed {
		path = m.workspace.GetInternalBinPath()
	}

	bins, err := m.fs.ListBinaries(path)
	if err != nil {
		return nil, err
	}

	var linked map[string]bool
	if managed {
		if linked, err = m.getLinkedBinaries(); err != nil {
			return nil, err
		}
	}

	binInfos := make([]model.BinaryInfo, 0, len(bins))
	for _, bin := range bins {
		info, infoErr := m.GetBinaryInfo(bin)
		if infoErr != nil {
			continue
		}

		if managed {
			realPath, resolveErr := m.fs.ResolvePath(bin)
			info.IsPinned = resolveErr == nil && linked[realPath]
		}

		binInfos = append(binInfos, info)
	}

	return binInfos, nil
}

// GetBinaryInfo gets the binary info for a given path leveraging the toolchain.
// It constructs the binary info from the binary's build info. It fails if the
// binary does not exist, is not a Go binary, or the binary was built without
// Go modules.
func (m *GoBinaryManager) GetBinaryInfo(path string) (model.BinaryInfo, error) {
	info, err := m.toolchain.GetBuildInfo(path)
	if err != nil {
		return model.BinaryInfo{}, err
	}

	installPath := path
	target, err := m.fs.GetSymlinkTarget(path)
	if err == nil {
		installPath = target
	}

	binInfo := model.BinaryInfo{
		Binary:      model.NewBinaryFromString(filepath.Base(path)),
		FullPath:    path,
		InstallPath: installPath,
		PackagePath: info.Path,
		Module:      model.NewModule(info.Main.Path, model.NewVersion(info.Main.Version)),
		ModuleSum:   info.Main.Sum,
		GoVersion:   info.GoVersion,
		IsManaged:   m.isManaged(path),
	}

	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			binInfo.CommitRevision = s.Value
		case "vcs.time":
			binInfo.CommitTime = s.Value
		case GOOSEnvVar:
			binInfo.OS = s.Value
		case GOARCHEnvVar:
			binInfo.Arch = s.Value
		default:
			if strings.HasPrefix(s.Key, "GO") {
				binInfo.Feature = s.Value
			}
			if strings.HasPrefix(s.Key, "CGO_") && s.Value != "" {
				binInfo.EnvVars = append(binInfo.EnvVars, s.Key+"="+s.Value)
			}
		}
	}

	// A managed binary is pinned by a link to it.
	if binInfo.IsManaged && installPath != path {
		binInfo.IsPinned = true
		_, _, binInfo.PinnedVersion = binInfo.GetPin()
	}

	return binInfo, nil
}

// GetBinaryRepository gets the repository URL for a binary leveraging the
// toolchain. It returns the repository URL from the module origin, falling back
// to the default repository URL if the module origin is not available.
func (m *GoBinaryManager) GetBinaryRepository(
	ctx context.Context,
	bin model.Binary,
) (string, error) {
	binInfo, err := m.GetBinaryInfo(filepath.Join(m.workspace.GetGoBinPath(), bin.String()))
	if err != nil {
		return "", err
	}

	modInfo, err := m.toolchain.GetModuleInfo(ctx, binInfo.Module)
	if err != nil && !errors.Is(err, toolchain.ErrModuleNotFound) {
		return "", err
	}

	repoURL := "https://" + binInfo.Module.Path
	if modInfo.Origin != nil && modInfo.Origin.URL != "" {
		repoURL = modInfo.Origin.URL
	}

	return repoURL, nil
}

// GetBinaryUpgradeInfo gets the upgrade information for a binary leveraging the
// toolchain. It first checks if the binary has a minor version upgrade
// available. Then, if the checkMajor flag is set, it checks if the binary has
// a major version upgrade available. It returns the upgrade information, or an
// error if the upgrade information cannot be determined (e.g. the module is
// not found).
func (m *GoBinaryManager) GetBinaryUpgradeInfo(
	ctx context.Context,
	info model.BinaryInfo,
	checkMajor bool,
) (model.BinaryUpgradeInfo, error) {
	binUpInfo := model.BinaryUpgradeInfo{
		BinaryInfo: info,
	}

	_, _, version := info.GetPin()
	mod, err := m.toolchain.GetLatestModuleVersion(ctx, model.NewModule(binUpInfo.Module.Path, version))
	if err != nil {
		return model.BinaryUpgradeInfo{}, err
	}

	binUpInfo.LatestModule = mod

	if checkMajor && version.IsLatest() {
		for {
			mod, err = m.toolchain.GetLatestModuleVersion(ctx, mod.NextMajorModule())
			if errors.Is(err, toolchain.ErrModuleNotFound) {
				break
			} else if err != nil {
				return model.BinaryUpgradeInfo{}, err
			}

			binUpInfo.LatestModule = mod
		}
	}

	binUpInfo.IsUpgradeAvailable = binUpInfo.Module.Version.Compare(binUpInfo.LatestModule.Version) < 0

	return binUpInfo, nil
}

// GetPrunablePaths gets the paths of the binaries in the internal binary directory
// that match the given one, except the ones linked from any known Go binary
// directory. It returns an error if no binary matches.
func (m *GoBinaryManager) GetPrunablePaths(bin model.Binary) ([]string, error) {
	binPaths, err := m.fs.ListBinaries(m.workspace.GetInternalBinPath())
	if err != nil {
		return nil, err
	}

	binPaths = slices.DeleteFunc(binPaths, func(path string) bool {
		return !model.NewBinaryFromString(filepath.Base(path)).IsPartOf(bin)
	})
	if len(binPaths) == 0 {
		return nil, toolchain.ErrBinaryNotFound
	}

	linked, err := m.getLinkedBinaries()
	if err != nil {
		return nil, err
	}

	prunable := make([]string, 0, len(binPaths))
	for _, path := range binPaths {
		realPath, resolveErr := m.fs.ResolvePath(path)
		if resolveErr != nil {
			return nil, resolveErr
		}

		if !linked[realPath] {
			prunable = append(prunable, path)
		}
	}

	return prunable, nil
}

// InstallPackage installs a package leveraging the toolchain. The binary gets
// the given name, or the default name of the package if the name is empty. If
// kind is major or minor, it pins the binary to the Go binary directory with the
// given kind. It fails if the name is already used by another package.
func (m *GoBinaryManager) InstallPackage(
	ctx context.Context,
	pkg model.Package,
	name string,
	kind model.Kind,
	onProgress func(status string),
) (model.Binary, error) {
	return m.buildAndInstall(ctx, pkg, name, kind, false, onProgress)
}

// buildAndInstall is like InstallPackage, but the name can also be used by the
// given replaced binaries. If rebuild is true, it also builds the dependencies again.
func (m *GoBinaryManager) buildAndInstall(
	ctx context.Context,
	pkg model.Package,
	name string,
	kind model.Kind,
	rebuild bool,
	onProgress func(status string),
	replaced ...model.BinaryInfo,
) (model.Binary, error) {
	logger := slog.Default().With("pkg", pkg.String())

	tempDir := m.workspace.GetInternalTempPath()

	logger.InfoContext(ctx, "creating internal binary temp directory")

	binTempDir, cleanup, err := m.fs.CreateTempDir(tempDir, pkg.GetBinaryName()+"-*")
	if err != nil {
		return model.Binary{}, err
	}
	defer func() { _ = cleanup() }()

	if err = m.toolchain.Install(ctx, binTempDir, pkg, rebuild, onProgress); err != nil {
		return model.Binary{}, err
	}

	builtPaths, err := m.fs.ListBinaries(binTempDir)
	if err != nil {
		return model.Binary{}, err
	} else if len(builtPaths) != 1 {
		return model.Binary{}, ErrNotSinglePackage
	}

	tempBinPath := builtPaths[0]

	info, err := m.GetBinaryInfo(tempBinPath)
	if err != nil {
		logger.ErrorContext(
			ctx, "error while getting build info for internal binary",
			"err", err, "temp_bin_path", tempBinPath,
		)
		return model.Binary{}, err
	}

	bin := model.NewBinary(info.Binary.Name, info.Module.Version, info.Binary.Extension)
	if name != "" {
		bin.Name = name
	}

	onProgress("installing")

	return bin, m.installBinary(ctx, tempBinPath, bin, kind, append(replaced, info)...)
}

// installBinary moves a built binary to the internal binary directory and links
// it in the Go binary directory. It changes nothing if the name is already used
// by a tool other than the given ones, or if the link was already created by
// this command for another version.
func (m *GoBinaryManager) installBinary(
	ctx context.Context,
	builtPath string,
	bin model.Binary,
	kind model.Kind,
	tools ...model.BinaryInfo,
) error {
	unlock, err := m.state.Lock()
	if err != nil {
		return err
	}
	defer unlock()

	binPath := filepath.Join(m.workspace.GetInternalBinPath(), bin.String())
	linkPath := filepath.Join(m.workspace.GetGoBinPath(), bin.GetTargetBinName(kind))
	logger := slog.Default().With("built_path", builtPath, "bin_path", binPath, "link_path", linkPath)

	if installed, ok := m.installed.Load(linkPath); ok && installed != binPath {
		return &LinkConflictError{Link: filepath.Base(linkPath)}
	}

	if err = m.checkManagedName(binPath, tools...); err != nil {
		return err
	}

	if err = m.checkLinkName(linkPath, bin.Name, tools...); err != nil {
		return err
	}

	if err = m.state.AddBinDir(m.workspace.GetGoBinPath()); err != nil {
		return err
	}

	logger.InfoContext(ctx, "moving binary to the internal binary directory")

	if err = m.fs.Move(builtPath, binPath); err != nil {
		logger.ErrorContext(ctx, "error while moving binary to the internal binary directory", "err", err)
		return err
	}

	logger.InfoContext(ctx, "replacing existing symlink for binary")

	if err = m.fs.ReplaceSymlink(binPath, linkPath); err != nil {
		return err
	}

	m.installed.Store(linkPath, binPath)

	return nil
}

// MigrateBinary migrates a binary to be managed internally. It gets the binary
// info, moves the binary from the go bin path to the internal bin path, and
// creates a symlink to the go bin path. It returns the managed binary. If dryRun
// is true, it only checks that the binary can be migrated.
func (m *GoBinaryManager) MigrateBinary(path string, dryRun bool) (model.Binary, error) {
	logger := slog.Default().With("path", path)

	unlock, err := m.state.Lock()
	if err != nil {
		return model.Binary{}, err
	}
	defer unlock()

	info, err := m.GetBinaryInfo(path)
	if err != nil {
		return model.Binary{}, err
	}

	if info.IsManaged {
		return model.Binary{}, ErrBinaryAlreadyManaged
	}

	bin := model.NewBinary(info.Binary.Name, info.Module.Version, info.Binary.Extension)
	internalBinPath := filepath.Join(m.workspace.GetInternalBinPath(), bin.String())

	if err = m.checkManagedName(internalBinPath, info); err != nil {
		return model.Binary{}, err
	}

	if dryRun {
		return bin, nil
	}

	if err = m.state.AddBinDir(m.workspace.GetGoBinPath()); err != nil {
		return model.Binary{}, err
	}

	logger.Info(
		"moving binary from go bin path to internal bin path",
		"go_bin_path", path, "internal_bin_path", internalBinPath,
	)

	return bin, m.fs.MoveWithSymlink(path, internalBinPath)
}

// PinBinary pins a binary to the Go binary directory with the given kind. It
// creates a symlink to the binary in the Go binary directory with names binary,
// binary-major, or binary-major.minor if kind is latest, major, or minor
// respectively. It returns the pinned binary.
func (m *GoBinaryManager) PinBinary(bin model.Binary, kind model.Kind) (model.Binary, error) {
	logger := slog.Default().With("bin", bin.String(), "kind", kind.String())

	unlock, err := m.state.Lock()
	if err != nil {
		return model.Binary{}, err
	}
	defer unlock()

	binPaths, err := m.fs.ListBinaries(m.workspace.GetInternalBinPath())
	if err != nil {
		return model.Binary{}, err
	}

	var matchPath string
	var matchBin model.Binary
	for _, binPath := range binPaths {
		intBin := model.NewBinaryFromString(filepath.Base(binPath))

		if !intBin.IsPartOf(bin) {
			continue
		}

		if matchPath == "" || intBin.Version.Compare(matchBin.Version) > 0 {
			matchPath = binPath
			matchBin = intBin
		}
	}

	if matchPath == "" {
		logger.Warn("binary not found")
		return model.Binary{}, toolchain.ErrBinaryNotFound
	}

	logger.Info("found binary to pin", "path", matchPath)

	targetPath := filepath.Join(m.workspace.GetGoBinPath(), matchBin.GetTargetBinName(kind))

	info, err := m.GetBinaryInfo(matchPath)
	if err != nil {
		return model.Binary{}, err
	}

	if err = m.checkLinkName(targetPath, matchBin.Name, info); err != nil {
		return model.Binary{}, err
	}

	logger.Info("replacing existing symlink for binary", "path", targetPath)

	if err = m.state.AddBinDir(m.workspace.GetGoBinPath()); err != nil {
		return model.Binary{}, err
	}

	return matchBin, m.fs.ReplaceSymlink(matchPath, targetPath)
}

// PruneBinary removes a binary from the internal binary directory. It fails if the
// binary does not exist, or if it is linked from any known Go binary directory.
func (m *GoBinaryManager) PruneBinary(path string) error {
	logger := slog.Default().With("path", path)

	unlock, err := m.state.Lock()
	if err != nil {
		return err
	}
	defer unlock()

	realPath, err := m.fs.ResolvePath(path)
	if errors.Is(err, os.ErrNotExist) {
		return toolchain.ErrBinaryNotFound
	} else if err != nil {
		return err
	}

	// It can be pinned after it was listed.
	linked, err := m.getLinkedBinaries()
	if err != nil {
		return err
	} else if linked[realPath] {
		return ErrBinaryPinned
	}

	if err = m.fs.Remove(path); err != nil {
		logger.Error("failed to remove binary", "err", err)
	}

	return err
}

// RebuildBinary builds the installed version of a binary and its dependencies
// again, with the same name and pin kind. It returns [ErrLocalBuild] if the
// binary was built from local source code, which cannot be downloaded.
func (m *GoBinaryManager) RebuildBinary(
	ctx context.Context,
	binFullPath string,
	onProgress func(status string),
) (model.Binary, error) {
	info, err := m.GetBinaryInfo(binFullPath)
	if err != nil {
		return model.Binary{}, err
	}

	if info.IsLocalBuild() {
		return model.Binary{}, ErrLocalBuild
	}

	name, kind, _ := info.GetPin()
	pkg := model.NewPackageWithVersion(info.PackagePath, info.Module.Version)

	return m.buildAndInstall(ctx, pkg, name, kind, true, onProgress)
}

// UninstallBinary uninstalls a binary by removing the binary file. It removes
// the binary from the go bin path for unmanaged binaries, or removes the
// symlink for managed binaries, and returns the managed binary that is kept. It
// returns an error if the binary cannot be found or removed.
func (m *GoBinaryManager) UninstallBinary(bin model.Binary) (model.Binary, error) {
	logger := slog.Default().With("bin", bin.String())

	unlock, err := m.state.Lock()
	if err != nil {
		return model.Binary{}, err
	}
	defer unlock()

	path := filepath.Join(m.workspace.GetGoBinPath(), bin.String())

	var managed model.Binary
	if m.isManaged(path) {
		realPath, resolveErr := m.fs.ResolvePath(path)
		if resolveErr != nil {
			return model.Binary{}, resolveErr
		}

		managed = model.NewBinaryFromString(filepath.Base(realPath))
	}

	err = m.fs.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		logger.Warn("binary not found")
	} else if err != nil {
		logger.Error("failed to remove binary", "err", err)
	}

	return managed, err
}

// UpgradeBinary upgrades a binary leveraging the toolchain. It installs a newer
// version if there is one, with the same name and pin kind. It returns the old
// and new versions, and calls onProgress with each step.
func (m *GoBinaryManager) UpgradeBinary(
	ctx context.Context,
	binFullPath string,
	majorUpgrade bool,
	onProgress func(status string),
) (model.BinaryUpgradeInfo, error) {
	onProgress("checking for updates")

	info, err := m.GetBinaryInfo(binFullPath)
	if err != nil {
		return model.BinaryUpgradeInfo{}, err
	}

	upgradeInfo, err := m.GetBinaryUpgradeInfo(ctx, info, majorUpgrade)
	if err != nil || !upgradeInfo.IsUpgradeAvailable {
		return upgradeInfo, err
	}

	name, kind, _ := info.GetPin()
	versions := upgradeInfo.VersionChange()

	// The new version has another package path if the module moved.
	_, err = m.buildAndInstall(ctx, upgradeInfo.GetUpgradePackage(), name, kind, false, func(status string) {
		onProgress(versions + "  " + status)
	}, info)

	return upgradeInfo, err
}

// isManaged checks if a binary is managed, which means that its real file is in
// the internal binary directory.
func (m *GoBinaryManager) isManaged(path string) bool {
	managed, err := m.fs.IsInDir(path, m.workspace.GetInternalBinPath())
	return err == nil && managed
}

// getLinkedBinaries returns the real paths of all binaries in the current Go
// binary directory and in the ones that gobin created links in before.
func (m *GoBinaryManager) getLinkedBinaries() (map[string]bool, error) {
	dirs, err := m.state.BinDirs()
	if err != nil {
		return nil, err
	}

	linked := map[string]bool{}
	for _, dir := range append(dirs, m.workspace.GetGoBinPath()) {
		if _, err = m.fs.ResolvePath(dir); errors.Is(err, os.ErrNotExist) {
			continue
		}

		bins, listErr := m.fs.ListBinaries(dir)
		if listErr != nil {
			return nil, listErr
		}

		for _, bin := range bins {
			realPath, resolveErr := m.fs.ResolvePath(bin)
			if resolveErr != nil {
				return nil, resolveErr
			}

			linked[realPath] = true
		}
	}

	return linked, nil
}

// checkManagedName checks that the name of a managed binary is free, or used by
// one of the given tools. After a module moves, the same name has versions from
// the old and the new path, so one matching version is enough. A binary from
// another tool is never overwritten.
func (m *GoBinaryManager) checkManagedName(path string, tools ...model.BinaryInfo) error {
	binPaths, err := m.fs.ListBinaries(m.workspace.GetInternalBinPath())
	if err != nil {
		return err
	}

	name := model.NewBinaryFromString(filepath.Base(path)).Name

	var isUsed bool
	var takenErr error
	for _, binPath := range binPaths {
		if model.NewBinaryFromString(filepath.Base(binPath)).Name != name {
			continue
		}

		info, infoErr := m.GetBinaryInfo(binPath)
		if infoErr != nil {
			continue
		}

		if slices.ContainsFunc(tools, info.IsSameTool) {
			isUsed = true
			continue
		}

		takenErr = &NameTakenError{Name: name, Package: info.PackagePath}
		if binPath == path {
			return takenErr
		}
	}

	if isUsed {
		return nil
	}

	return takenErr
}

// checkLinkName checks that a path in the Go binary directory is free, used by
// one of the given tools, or a link to a managed binary with the given name.
// Replacing such a link loses nothing, because the managed binary is kept.
func (m *GoBinaryManager) checkLinkName(path, name string, tools ...model.BinaryInfo) error {
	info, err := m.GetBinaryInfo(path)
	if errors.Is(err, toolchain.ErrBinaryNotFound) {
		return nil
	} else if err != nil {
		return &NameTakenError{Name: filepath.Base(path)}
	}

	if slices.ContainsFunc(tools, info.IsSameTool) ||
		info.IsManaged && model.NewBinaryFromString(filepath.Base(info.InstallPath)).Name == name {
		return nil
	}

	return &NameTakenError{Name: filepath.Base(path), Package: info.PackagePath}
}

// getBinaryPlatform returns the platform of a binary based on the build info.
func getBinaryPlatform(info *buildinfo.BuildInfo) string {
	var goOS, goArch string
	for _, s := range info.Settings {
		switch s.Key {
		case GOOSEnvVar:
			goOS = s.Value
		case GOARCHEnvVar:
			goArch = s.Value
		}
	}

	return goOS + "/" + goArch
}
