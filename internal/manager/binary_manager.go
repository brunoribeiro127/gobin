package manager

import (
	"context"
	"debug/buildinfo"
	"errors"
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
	// InstallPackage installs a package.
	InstallPackage(
		ctx context.Context,
		pkg model.Package,
		name string,
		kind model.Kind,
	) error
	// MigrateBinary migrates a binary to be managed internally.
	MigrateBinary(
		path string,
	) error
	// PinBinary pins a binary to the Go binary directory with the given kind.
	PinBinary(
		bin model.Binary,
		kind model.Kind,
	) error
	// PruneBinary prunes binaries from the internal binary directory.
	PruneBinary(
		bin model.Binary,
	) error
	// RebuildBinary builds the installed version of a binary again.
	RebuildBinary(
		ctx context.Context,
		binFullPath string,
	) error
	// UninstallBinary uninstalls a binary.
	UninstallBinary(
		bin model.Binary,
	) error
	// UpgradeBinary upgrades a binary.
	UpgradeBinary(
		ctx context.Context,
		binFullPath string,
		majorUpgrade bool,
	) error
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
// binary is not a Go binary, the build info cannot be read, or the binary was
// built without Go modules). It also checks for vulnerabilities in the binary.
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
		retracted, deprecated, modErr := m.diagnoseGoModFile(
			ctx, model.NewModule(buildInfo.Main.Path, model.NewVersion(buildInfo.Main.Version)),
		)
		if modErr != nil {
			return model.BinaryDiagnostic{}, modErr
		}

		diagnostic.Retracted = retracted
		diagnostic.Deprecated = deprecated
	}

	diagnostic.Vulnerabilities, err = m.toolchain.VulnCheck(ctx, path)
	if err != nil {
		return model.BinaryDiagnostic{}, err
	}

	return diagnostic, nil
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

	modOrigin, err := m.toolchain.GetModuleOrigin(ctx, binInfo.Module)
	if err != nil &&
		!errors.Is(err, toolchain.ErrModuleNotFound) &&
		!errors.Is(err, toolchain.ErrModuleOriginNotAvailable) {
		return "", err
	}

	repoURL := "https://" + binInfo.Module.Path
	if modOrigin != nil {
		repoURL = modOrigin.URL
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

	version := info.Binary.GetPinnedVersion()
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

// InstallPackage installs a package leveraging the toolchain. The binary gets
// the given name, or the default name of the package if the name is empty. If
// kind is major or minor, it pins the binary to the Go binary directory with the
// given kind. It fails if the name is already used by another package.
func (m *GoBinaryManager) InstallPackage(
	ctx context.Context,
	pkg model.Package,
	name string,
	kind model.Kind,
) error {
	return m.buildAndInstall(ctx, pkg, name, kind, false)
}

// buildAndInstall is like InstallPackage, but the name can also be used by the
// given replaced binaries. If rebuild is true, it also builds the dependencies again.
func (m *GoBinaryManager) buildAndInstall(
	ctx context.Context,
	pkg model.Package,
	name string,
	kind model.Kind,
	rebuild bool,
	replaced ...model.BinaryInfo,
) error {
	logger := slog.Default().With("pkg", pkg.String())

	tempDir := m.workspace.GetInternalTempPath()
	builtName := pkg.GetBinaryName()
	if name == "" {
		name = builtName
	}

	logger.InfoContext(ctx, "creating internal binary temp directory")

	binTempDir, cleanup, err := m.fs.CreateTempDir(tempDir, builtName+"-*")
	if err != nil {
		return err
	}
	defer func() { _ = cleanup() }()

	if err = m.toolchain.Install(ctx, binTempDir, pkg, rebuild); err != nil {
		return err
	}

	var extension string
	if m.runtime.OS() == system.OSWindows {
		extension = ".exe"
	}
	tempBinPath := filepath.Join(binTempDir, builtName+extension)

	info, err := m.GetBinaryInfo(tempBinPath)
	if err != nil {
		logger.ErrorContext(
			ctx, "error while getting build info for internal binary",
			"err", err, "temp_bin_path", tempBinPath,
		)
		return err
	}

	bin := model.NewBinary(name, info.Module.Version, extension)

	return m.installBinary(ctx, tempBinPath, bin, kind, append(replaced, info)...)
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
// creates a symlink to the go bin path.
func (m *GoBinaryManager) MigrateBinary(path string) error {
	logger := slog.Default().With("path", path)

	unlock, err := m.state.Lock()
	if err != nil {
		return err
	}
	defer unlock()

	info, err := m.GetBinaryInfo(path)
	if err != nil {
		return err
	}

	if info.IsManaged {
		return ErrBinaryAlreadyManaged
	}

	bin := model.NewBinary(info.Binary.Name, info.Module.Version, filepath.Ext(path))
	internalBinPath := filepath.Join(m.workspace.GetInternalBinPath(), bin.String())

	logger.Info(
		"moving binary from go bin path to internal bin path",
		"go_bin_path", path, "internal_bin_path", internalBinPath,
	)

	if err = m.checkManagedName(internalBinPath, info); err != nil {
		return err
	}

	if err = m.state.AddBinDir(m.workspace.GetGoBinPath()); err != nil {
		return err
	}

	return m.fs.MoveWithSymlink(path, internalBinPath)
}

// PinBinary pins a binary to the Go binary directory with the given kind. It
// creates a symlink to the binary in the Go binary directory with names binary,
// binary-major, or binary-major.minor if kind is latest, major, or minor
// respectively.
func (m *GoBinaryManager) PinBinary(bin model.Binary, kind model.Kind) error {
	logger := slog.Default().With("bin", bin.String(), "kind", kind.String())

	unlock, err := m.state.Lock()
	if err != nil {
		return err
	}
	defer unlock()

	binPaths, err := m.fs.ListBinaries(m.workspace.GetInternalBinPath())
	if err != nil {
		return err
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
		return toolchain.ErrBinaryNotFound
	}

	logger.Info("found binary to pin", "path", matchPath)

	targetPath := filepath.Join(m.workspace.GetGoBinPath(), matchBin.GetTargetBinName(kind))

	info, err := m.GetBinaryInfo(matchPath)
	if err != nil {
		return err
	}

	if err = m.checkLinkName(targetPath, matchBin.Name, info); err != nil {
		return err
	}

	logger.Info("replacing existing symlink for binary", "path", targetPath)

	if err = m.state.AddBinDir(m.workspace.GetGoBinPath()); err != nil {
		return err
	}

	return m.fs.ReplaceSymlink(matchPath, targetPath)
}

// PruneBinary prunes binaries from the internal binary directory identified by
// the given binary. It keeps binaries that are linked from any known Go binary
// directory. It returns an error if no binary matches, or if binaries cannot be
// listed or removed.
func (m *GoBinaryManager) PruneBinary(bin model.Binary) error {
	logger := slog.Default().With("bin", bin.String())

	unlock, err := m.state.Lock()
	if err != nil {
		return err
	}
	defer unlock()

	binPaths, err := m.fs.ListBinaries(m.workspace.GetInternalBinPath())
	if err != nil {
		return err
	}

	binPaths = slices.DeleteFunc(binPaths, func(path string) bool {
		return !model.NewBinaryFromString(filepath.Base(path)).IsPartOf(bin)
	})
	if len(binPaths) == 0 {
		logger.Warn("binary not found")
		return toolchain.ErrBinaryNotFound
	}

	linked, err := m.getLinkedBinaries()
	if err != nil {
		return err
	}

	var errs []error
	for _, binPath := range binPaths {
		realPath, resolveErr := m.fs.ResolvePath(binPath)
		if resolveErr != nil {
			errs = append(errs, resolveErr)
			continue
		}

		if linked[realPath] {
			logger.Info("skipping prune for pinned binary", "path", binPath)
			continue
		}

		if removeErr := m.fs.Remove(binPath); removeErr != nil {
			logger.Error("failed to remove binary", "err", removeErr, "path", binPath)
			errs = append(errs, removeErr)
		}
	}

	return errors.Join(errs...)
}

// RebuildBinary builds the installed version of a binary and its dependencies
// again, with the same name and pin kind. It returns [ErrLocalBuild] if the
// binary was built from local source code, which cannot be downloaded.
func (m *GoBinaryManager) RebuildBinary(ctx context.Context, binFullPath string) error {
	info, err := m.GetBinaryInfo(binFullPath)
	if err != nil {
		return err
	}

	if info.IsLocalBuild() {
		return ErrLocalBuild
	}

	name, kind := getInstalledNameAndKind(info)
	pkg := model.NewPackageWithVersion(info.PackagePath, info.Module.Version)

	return m.buildAndInstall(ctx, pkg, name, kind, true)
}

// UninstallBinary uninstalls a binary by removing the binary file. It removes
// the binary from the go bin path for unmanaged binaries, or removes the
// symlink for managed binaries. It returns an error if the binary cannot be
// found or removed.
func (m *GoBinaryManager) UninstallBinary(bin model.Binary) error {
	logger := slog.Default().With("bin", bin.String())

	unlock, err := m.state.Lock()
	if err != nil {
		return err
	}
	defer unlock()

	err = m.fs.Remove(filepath.Join(m.workspace.GetGoBinPath(), bin.String()))
	if errors.Is(err, os.ErrNotExist) {
		logger.Warn("binary not found")
	} else if err != nil {
		logger.Error("failed to remove binary", "err", err)
	}

	return err
}

// UpgradeBinary upgrades a binary leveraging the toolchain. It installs a newer
// version if there is one, with the same name and pin kind.
func (m *GoBinaryManager) UpgradeBinary(
	ctx context.Context,
	binFullPath string,
	majorUpgrade bool,
) error {
	info, err := m.GetBinaryInfo(binFullPath)
	if err != nil {
		return err
	}

	binUpInfo, err := m.GetBinaryUpgradeInfo(ctx, info, majorUpgrade)
	if err != nil {
		return err
	}

	if !binUpInfo.IsUpgradeAvailable {
		return nil
	}

	name, kind := getInstalledNameAndKind(info)

	// The new version has another package path if the module moved.
	return m.buildAndInstall(ctx, binUpInfo.GetUpgradePackage(), name, kind, false, info)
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

// getInstalledNameAndKind returns the name and the pin kind that a binary was
// installed with.
func getInstalledNameAndKind(info model.BinaryInfo) (string, model.Kind) {
	name := model.NewPackage(info.PackagePath).GetBinaryName()
	if info.IsManaged {
		name = model.NewBinaryFromString(filepath.Base(info.InstallPath)).Name
	}

	kind := info.Binary.GetPinKind()

	switch {
	case info.Binary.Name == name:
		return name, model.KindLatest
	case kind == model.KindLatest:
		return info.Binary.Name, kind
	default:
		return name, kind
	}
}

// diagnoseGoModFile diagnoses the Go module file for a given module and
// version leveraging the toolchain. It returns the retracted and deprecated
// information if available.
func (m *GoBinaryManager) diagnoseGoModFile(
	ctx context.Context,
	module model.Module,
) (string, string, error) {
	modFile, err := m.toolchain.GetModuleFile(ctx, model.NewLatestModule(module.Path))
	if err != nil {
		return "", "", err
	}

	var retracted string
	for _, r := range modFile.Retract {
		if model.NewVersion(r.Low).Compare(module.Version) <= 0 &&
			model.NewVersion(r.High).Compare(module.Version) >= 0 {
			retracted = r.Rationale
		}
	}

	var deprecated string
	if modFile.Module != nil && modFile.Module.Deprecated != "" {
		deprecated = modFile.Module.Deprecated
	}

	return retracted, deprecated, nil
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
