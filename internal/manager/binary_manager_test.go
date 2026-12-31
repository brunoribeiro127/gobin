package manager_test

import (
	"context"
	"debug/buildinfo"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/brunoribeiro127/gobin/internal/manager"
	"github.com/brunoribeiro127/gobin/internal/model"
	"github.com/brunoribeiro127/gobin/internal/state"
	"github.com/brunoribeiro127/gobin/internal/system"
	systemmocks "github.com/brunoribeiro127/gobin/internal/system/mocks"
	"github.com/brunoribeiro127/gobin/internal/toolchain"
)

const (
	projModule  = "example.com/org/proj"
	projPackage = projModule + "/cmd/proj"
	// clashPackage has the same binary name as projPackage.
	clashPackage = "example.com/clash/cmd/proj"
	// movedPackage is from a module that is now example.com/after.
	movedPackage = "example.com/before/cmd/moved"
)

var (
	errToolchain  = errors.New("toolchain failed")
	errFileSystem = errors.New("file system failed")
)

func TestGoBinaryManager_DiagnoseBinary(t *testing.T) {
	t.Parallel()

	const pseudoVersion = "v0.0.0-20250714171936-2fc2d3f24795"

	type versions = struct{ Actual, Expected string }

	paths := []string{"/go/bin/proj", "/usr/local/bin/proj"}
	vulns := []model.Vulnerability{{ID: "GO-2025-3770", URL: "https://pkg.go.dev/vuln/GO-2025-3770"}}

	cases := map[string]struct {
		prepare     func(f *fixture)
		expected    model.BinaryDiagnostic
		expectedErr error
	}{
		"success-no-issues": {
			prepare: func(f *fixture) {
				f.addManaged("proj@v1.0.0")
				require.NoError(f.t, os.Symlink(f.managedPath("proj@v1.0.0"), f.linkPath("proj")))
				f.fs.locations = paths[:1]
			},
			expected: model.BinaryDiagnostic{
				IsRebuildable: true,
				Version:       "v1.0.0",
				Name:          exe("proj"),
				GoVersion:     versions{"go1.27.0", "go1.27.0"},
				Platform:      versions{"linux/amd64", "linux/amd64"},
			},
		},
		"success-has-issues": {
			prepare: func(f *fixture) {
				f.addUnmanaged("proj", projPackage, pseudoVersion)
				f.fs.locations = paths
				f.toolchain.settings = []debug.BuildSetting{
					{Key: "GOOS", Value: "darwin"},
					{Key: "GOARCH", Value: "arm64"},
				}
				f.toolchain.vulns = vulns
				f.toolchain.moduleInfo = model.ModuleInfo{Retracted: "retracted", Deprecated: "deprecated"}
				f.toolchain.latest = map[string]model.Module{
					projModule + "@latest": model.NewModule(projModule, "v1.0.0"),
				}
			},
			expected: model.BinaryDiagnostic{
				IsRebuildable:    true,
				Version:          pseudoVersion,
				Name:             exe("proj"),
				DuplicatesInPath: paths,
				IsNotManaged:     true,
				IsPseudoVersion:  true,
				GoVersion:        versions{"go1.27.0", "go1.27.0"},
				Platform:         versions{"darwin/arm64", "linux/amd64"},
				Retracted:        "retracted",
				Deprecated:       "deprecated",
				Vulnerabilities:  vulns,
				HasUpgrade:       true,
			},
		},
		"success-no-newer-version": {
			prepare: func(f *fixture) {
				f.addUnmanaged("proj", projPackage, "v1.0.0")
				f.fs.locations = paths[:1]
				f.toolchain.vulns = vulns
				f.toolchain.latest = map[string]model.Module{
					projModule + "@latest": model.NewModule(projModule, "v1.0.0"),
				}
			},
			expected: model.BinaryDiagnostic{
				IsRebuildable:   true,
				Version:         "v1.0.0",
				Name:            exe("proj"),
				IsNotManaged:    true,
				GoVersion:       versions{"go1.27.0", "go1.27.0"},
				Platform:        versions{"linux/amd64", "linux/amd64"},
				Vulnerabilities: vulns,
			},
		},
		"success-failed-upgrade-check": {
			prepare: func(f *fixture) {
				f.addUnmanaged("proj", projPackage, "v1.0.0")
				f.fs.locations = paths[:1]
				f.toolchain.vulns = vulns
				f.toolchain.latestErrs = map[string]error{projModule + "@latest": errToolchain}
			},
			expected: model.BinaryDiagnostic{
				IsRebuildable:   true,
				Version:         "v1.0.0",
				Name:            exe("proj"),
				IsNotManaged:    true,
				GoVersion:       versions{"go1.27.0", "go1.27.0"},
				Platform:        versions{"linux/amd64", "linux/amd64"},
				Vulnerabilities: vulns,
				FailedChecks:    []error{fmt.Errorf("could not check for a newer version: %w", errToolchain)},
			},
		},
		"success-local-build": {
			prepare: func(f *fixture) {
				f.writeFile(f.linkPath("proj"), binaryContent(projPackage, "(devel)", ""))
			},
			expected: model.BinaryDiagnostic{
				Version:      "(devel)",
				Name:         exe("proj"),
				NotInPath:    true,
				IsNotManaged: true,
				IsOrphaned:   true,
				GoVersion:    versions{"go1.27.0", "go1.27.0"},
				Platform:     versions{"linux/amd64", "linux/amd64"},
			},
		},
		"success-local-build-pushed": {
			prepare: func(f *fixture) {
				f.writeFile(f.linkPath("proj"), binaryContent(projPackage, pseudoVersion, ""))
				f.fs.locations = paths[:1]
				f.toolchain.latest = map[string]model.Module{
					projModule + "@" + pseudoVersion: model.NewModule(projModule, pseudoVersion),
				}
			},
			expected: model.BinaryDiagnostic{
				Version:         pseudoVersion,
				Name:            exe("proj"),
				IsNotManaged:    true,
				IsPseudoVersion: true,
				IsOrphaned:      true,
				IsRebuildable:   true,
				GoVersion:       versions{"go1.27.0", "go1.27.0"},
				Platform:        versions{"linux/amd64", "linux/amd64"},
			},
		},
		"success-built-without-go-modules": {
			prepare:  func(f *fixture) { f.writeFile(f.linkPath("proj"), "MZ") },
			expected: model.BinaryDiagnostic{Name: exe("proj"), NotBuiltWithGoModules: true},
		},
		"success-failed-checks": {
			prepare: func(f *fixture) {
				f.addUnmanaged("proj", projPackage, "v1.0.0")
				f.fs.locations = paths[:1]
				f.toolchain.moduleErr, f.toolchain.vulnErr = errToolchain, errToolchain
			},
			expected: model.BinaryDiagnostic{
				IsRebuildable: true,
				Version:       "v1.0.0",
				Name:          exe("proj"),
				IsNotManaged:  true,
				GoVersion:     versions{"go1.27.0", "go1.27.0"},
				Platform:      versions{"linux/amd64", "linux/amd64"},
				FailedChecks: []error{
					fmt.Errorf("could not check retractions and deprecations: %w", errToolchain),
					fmt.Errorf("could not check vulnerabilities: %w", errToolchain),
				},
			},
		},
		"error-not-found": {
			prepare:     func(*fixture) {},
			expectedErr: toolchain.ErrBinaryNotFound,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.toolchain.settings = []debug.BuildSetting{{Key: "GOOS", Value: "linux"}, {Key: "GOARCH", Value: "amd64"}}
			tc.prepare(f)

			diagnostic, err := f.manager.DiagnoseBinary(t.Context(), f.linkPath("proj"))
			require.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expected, diagnostic)
		})
	}
}

func TestGoBinaryManager_AllBinaryInfos(t *testing.T) {
	t.Parallel()

	type binaryState struct{ isManaged, isPinned bool }

	cases := map[string]struct {
		managed     bool
		prepare     func(f *fixture)
		expected    map[string]binaryState
		expectedErr require.ErrorAssertionFunc
	}{
		"success-go-bin-path": {
			expected: map[string]binaryState{
				"proj":    {isManaged: true, isPinned: true},
				"proj-v1": {isManaged: true, isPinned: true},
				"tool":    {},
			},
			expectedErr: require.NoError,
		},
		"success-managed": {
			managed: true,
			expected: map[string]binaryState{
				"proj@v1.0.0": {isManaged: true, isPinned: true},
				"proj@v1.1.0": {isManaged: true, isPinned: true},
				"proj@v1.2.0": {isManaged: true},
			},
			expectedErr: require.NoError,
		},
		"error-missing-go-bin-path": {
			prepare: func(f *fixture) {
				require.NoError(f.t, os.RemoveAll(f.workspace.GoBinPath()))
			},
			expected:    map[string]binaryState{},
			expectedErr: isError(os.ErrNotExist),
		},
		"error-unreadable-state": {
			managed:     true,
			prepare:     (*fixture).breakState,
			expected:    map[string]binaryState{},
			expectedErr: isStateError,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.install(projPackage+"@v1.0.0", "", model.KindMajor)
			f.install(projPackage+"@v1.1.0", "", model.KindLatest)
			f.addManaged("proj@v1.2.0")
			f.addUnmanaged("tool", "example.com/tool", "v1.0.0")
			f.writeFile(f.linkPath("not-go"), "MZ")
			if tc.prepare != nil {
				tc.prepare(f)
			}

			infos, err := f.manager.AllBinaryInfos(tc.managed)
			tc.expectedErr(t, err)

			states := map[string]binaryState{}
			for _, info := range infos {
				binName := strings.TrimSuffix(filepath.Base(info.FullPath), exe(""))
				states[binName] = binaryState{info.IsManaged, info.IsPinned}
			}
			assert.Equal(t, tc.expected, states)
		})
	}
}

func TestGoBinaryManager_BinaryInfo(t *testing.T) {
	t.Parallel()

	settings := []debug.BuildSetting{
		{Key: "vcs.revision", Value: "dac745d99aac"},
		{Key: "vcs.time", Value: "2025-07-29T19:14:54Z"},
		{Key: "GOOS", Value: "darwin"},
		{Key: "GOARCH", Value: "arm64"},
		{Key: "GOARM64", Value: "v8.0"},
		{Key: "CGO_ENABLED", Value: "1"},
		{Key: "CGO_CFLAGS", Value: ""},
	}

	cases := map[string]struct {
		prepare     func(f *fixture)
		dep         debug.Module
		installPath func(f *fixture) string
		isManaged   bool
		pinned      model.Version
		isReplaced  bool
		expectedErr error
	}{
		"success-unmanaged": {
			prepare:     func(f *fixture) { f.addUnmanaged("proj", projPackage, "v1.0.0") },
			installPath: func(f *fixture) string { return f.linkPath("proj") },
		},
		"success-managed": {
			prepare:     func(f *fixture) { f.install(projPackage+"@v1.0.0", "", model.KindLatest) },
			installPath: func(f *fixture) string { return f.managedPath("proj@v1.0.0") },
			isManaged:   true,
			pinned:      model.NewLatestVersion(),
		},
		"success-replaced-module": {
			prepare:     func(f *fixture) { f.addUnmanaged("proj", projPackage, "v1.0.0") },
			dep:         debug.Module{Version: "v1.0.0", Replace: &debug.Module{Path: "../lib"}},
			installPath: func(f *fixture) string { return f.linkPath("proj") },
			isReplaced:  true,
		},
		"success-workspace-module": {
			prepare:     func(f *fixture) { f.addUnmanaged("proj", projPackage, "v1.0.0") },
			dep:         debug.Module{Version: "(devel)"},
			installPath: func(f *fixture) string { return f.linkPath("proj") },
			isReplaced:  true,
		},
		"error-not-found": {
			prepare:     func(*fixture) {},
			expectedErr: toolchain.ErrBinaryNotFound,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.toolchain.settings = settings
			f.toolchain.deps = []*debug.Module{&tc.dep}
			tc.prepare(f)

			info, err := f.manager.BinaryInfo(f.linkPath("proj"))
			require.ErrorIs(t, err, tc.expectedErr)
			if tc.expectedErr != nil {
				return
			}

			assert.Equal(t, model.BinaryInfo{
				Binary:         binary("proj"),
				FullPath:       f.linkPath("proj"),
				InstallPath:    tc.installPath(f),
				PackagePath:    projPackage,
				Module:         model.NewModule(projModule, model.NewVersion("v1.0.0")),
				ModuleSum:      "h1:sum",
				GoVersion:      "go1.27.0",
				CommitRevision: "dac745d99aac",
				CommitTime:     "2025-07-29T19:14:54Z",
				OS:             "darwin",
				Arch:           "arm64",
				Feature:        "v8.0",
				EnvVars:        []string{"CGO_ENABLED=1"},
				IsManaged:      tc.isManaged,
				IsPinned:       tc.isManaged,
				PinnedVersion:  tc.pinned,

				HasReplacedModules: tc.isReplaced,
			}, info)
		})
	}
}

func TestGoBinaryManager_BinaryRepository(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		bin         string
		moduleInfo  model.ModuleInfo
		moduleErr   error
		expected    string
		expectedErr error
	}{
		"success-module-origin": {
			bin:        "proj",
			moduleInfo: model.ModuleInfo{Origin: &model.ModuleOrigin{URL: "https://github.com/org/proj"}},
			expected:   "https://github.com/org/proj",
		},
		"success-origin-not-available": {
			bin:      "proj",
			expected: "https://" + projModule,
		},
		"success-module-not-found": {
			bin:       "proj",
			moduleErr: toolchain.ErrModuleNotFound,
			expected:  "https://" + projModule,
		},
		"error-binary-not-found": {bin: "missing", expectedErr: toolchain.ErrBinaryNotFound},
		"error-module-origin":    {bin: "proj", moduleErr: errToolchain, expectedErr: errToolchain},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.addUnmanaged("proj", projPackage, "v1.0.0")
			f.toolchain.moduleInfo, f.toolchain.moduleErr = tc.moduleInfo, tc.moduleErr

			repository, err := f.manager.BinaryRepository(t.Context(), binary(tc.bin))
			require.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expected, repository)
		})
	}
}

func TestGoBinaryManager_BinaryUpgradeInfo(t *testing.T) {
	t.Parallel()

	const v2Module, v3Module, brokenModule = projModule + "/v2", projModule + "/v3", "example.com/broken"

	latest := map[string]model.Module{
		projModule + "@latest":   model.NewModule(projModule, model.NewVersion("v1.2.0")),
		projModule + "@v1":       model.NewModule(projModule, model.NewVersion("v1.2.0")),
		projModule + "@v1.0":     model.NewModule(projModule, model.NewVersion("v1.0.5")),
		v2Module + "@latest":     model.NewModule(v2Module, model.NewVersion("v2.0.0")),
		v3Module + "@latest":     model.NewModule(v3Module, model.NewVersion("v3.0.0")),
		brokenModule + "@latest": model.NewModule(brokenModule, model.NewVersion("v1.0.0")),
	}

	cases := map[string]struct {
		bin                string
		module             string
		major              bool
		expected           string
		isUpgradeAvailable bool
		expectedErr        error
	}{
		"success-minor-up-to-date": {bin: "proj", module: projModule + "@v1.2.0", expected: projModule + "@v1.2.0"},
		"success-minor": {
			bin: "proj", module: projModule + "@v1.0.0", expected: projModule + "@v1.2.0", isUpgradeAvailable: true,
		},
		"success-major-up-to-date": {
			bin: "proj", module: v3Module + "@v3.0.0", major: true, expected: v3Module + "@v3.0.0",
		},
		"success-major": {
			bin:                "proj",
			module:             v2Module + "@v2.0.0",
			major:              true,
			expected:           v3Module + "@v3.0.0",
			isUpgradeAvailable: true,
		},
		"success-several-majors": {
			bin:                "proj",
			module:             projModule + "@v1.2.0",
			major:              true,
			expected:           v3Module + "@v3.0.0",
			isUpgradeAvailable: true,
		},
		"success-pinned-major": {
			bin:                "proj-v1",
			module:             projModule + "@v1.0.0",
			major:              true,
			expected:           projModule + "@v1.2.0",
			isUpgradeAvailable: true,
		},
		"success-pinned-minor": {
			bin:                "proj-v1.0",
			module:             projModule + "@v1.0.0",
			major:              true,
			expected:           projModule + "@v1.0.5",
			isUpgradeAvailable: true,
		},
		"error-minor": {bin: "local", module: "example.com/local@v1.0.0", expectedErr: toolchain.ErrModuleNotFound},
		"error-major": {bin: "broken", module: brokenModule + "@v1.0.0", major: true, expectedErr: errToolchain},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.toolchain.latest = latest
			f.toolchain.latestErrs = map[string]error{brokenModule + "/v2@latest": errToolchain}

			path, version, _ := strings.Cut(tc.module, "@")
			info := model.BinaryInfo{
				Binary:      model.NewBinaryFromString(tc.bin),
				PackagePath: path,
				Module:      model.NewModule(path, model.NewVersion(version)),
			}

			actual, err := f.manager.BinaryUpgradeInfo(t.Context(), info, tc.major)
			require.ErrorIs(t, err, tc.expectedErr)
			if tc.expectedErr != nil {
				return
			}

			assert.Equal(t, info, actual.BinaryInfo)
			assert.Equal(t, tc.expected, actual.LatestModule.String())
			assert.Equal(t, tc.isUpgradeAvailable, actual.IsUpgradeAvailable)
		})
	}
}

func TestGoBinaryManager_PrunablePaths(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		prepare     func(f *fixture)
		bin         string
		expectedErr require.ErrorAssertionFunc
		expected    []string
	}{
		"success-all-versions": {
			bin:         "proj",
			expectedErr: require.NoError,
			expected:    []string{"proj@v1.1.0", "proj@v1.2.0", "proj@v2.0.0"},
		},
		"success-major-version": {
			bin:         "proj@v1",
			expectedErr: require.NoError,
			expected:    []string{"proj@v1.1.0", "proj@v1.2.0"},
		},
		"success-only-pinned": {
			bin:         "proj@v1.0.0",
			expectedErr: require.NoError,
		},
		"success-linked-from-another-go-bin-path": {
			prepare: func(f *fixture) {
				otherGoBin := f.t.TempDir()
				require.NoError(f.t, os.Symlink(f.managedPath("proj@v1.1.0"), filepath.Join(otherGoBin, exe("proj"))))
				require.NoError(f.t, f.state.AddBinDir(otherGoBin))
				require.NoError(f.t, f.state.AddBinDir(filepath.Join(otherGoBin, "missing")))
			},
			bin:         "proj",
			expectedErr: require.NoError,
			expected:    []string{"proj@v1.2.0", "proj@v2.0.0"},
		},
		"error-not-found": {
			bin:         "missing",
			expectedErr: isError(toolchain.ErrBinaryNotFound),
		},
		"error-unreadable-state": {
			prepare:     (*fixture).breakState,
			bin:         "proj",
			expectedErr: isStateError,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.install(projPackage+"@v1.0.0", "", model.KindLatest)
			f.addManaged("proj@v1.1.0", "proj@v1.2.0", "proj@v2.0.0", "other@v1.0.0")
			if tc.prepare != nil {
				tc.prepare(f)
			}

			var expected []string
			for _, bin := range tc.expected {
				expected = append(expected, f.managedPath(bin))
			}

			paths, err := f.manager.PrunablePaths(binary(tc.bin))
			tc.expectedErr(t, err)
			assert.ElementsMatch(t, expected, paths)
		})
	}
}

func TestGoBinaryManager_InstallPackage(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		prepare         func(f *fixture)
		pkg             string
		name            string
		kind            model.Kind
		expectedErr     require.ErrorAssertionFunc
		expectedLinks   map[string]string
		expectedManaged []string
	}{
		"success-latest": {
			pkg:             projPackage,
			kind:            model.KindLatest,
			expectedErr:     require.NoError,
			expectedLinks:   map[string]string{"proj": "proj@v1.2.0"},
			expectedManaged: []string{"proj@v1.2.0"},
		},
		"success-major": {
			pkg:             projPackage,
			kind:            model.KindMajor,
			expectedErr:     require.NoError,
			expectedLinks:   map[string]string{"proj-v1": "proj@v1.2.0"},
			expectedManaged: []string{"proj@v1.2.0"},
		},
		"success-minor": {
			pkg:             projPackage,
			kind:            model.KindMinor,
			expectedErr:     require.NoError,
			expectedLinks:   map[string]string{"proj-v1.2": "proj@v1.2.0"},
			expectedManaged: []string{"proj@v1.2.0"},
		},
		"success-version": {
			pkg:             projPackage + "@v1.0.0",
			kind:            model.KindLatest,
			expectedErr:     require.NoError,
			expectedLinks:   map[string]string{"proj": "proj@v1.0.0"},
			expectedManaged: []string{"proj@v1.0.0"},
		},
		"success-package-ending-in-major-version": {
			pkg:             projModule + "/v2@v2.0.0",
			kind:            model.KindLatest,
			expectedErr:     require.NoError,
			expectedLinks:   map[string]string{"proj": "proj@v2.0.0"},
			expectedManaged: []string{"proj@v2.0.0"},
		},
		"success-custom-name": {
			pkg:             projPackage,
			name:            "custom",
			kind:            model.KindMajor,
			expectedErr:     require.NoError,
			expectedLinks:   map[string]string{"custom-v1": "custom@v1.2.0"},
			expectedManaged: []string{"custom@v1.2.0"},
		},
		"success-replace-unmanaged-with-new-major": {
			prepare:         func(f *fixture) { f.addUnmanaged("proj", projPackage, "v0.1.0") },
			pkg:             projModule + "/v2/cmd/proj",
			kind:            model.KindLatest,
			expectedErr:     require.NoError,
			expectedLinks:   map[string]string{"proj": "proj@v2.0.0"},
			expectedManaged: []string{"proj@v2.0.0"},
		},
		"success-unreadable-managed-binary": {
			prepare:         func(f *fixture) { f.writeFile(f.managedPath("proj@v1.0.0"), "MZ") },
			pkg:             projPackage,
			kind:            model.KindLatest,
			expectedErr:     require.NoError,
			expectedLinks:   map[string]string{"proj": "proj@v1.2.0"},
			expectedManaged: []string{"proj@v1.0.0", "proj@v1.2.0"},
		},
		"error-install": {
			prepare:       func(f *fixture) { f.toolchain.installErr = errToolchain },
			pkg:           projPackage,
			kind:          model.KindLatest,
			expectedErr:   isError(errToolchain),
			expectedLinks: map[string]string{},
		},
		"error-name-taken-by-managed-binary": {
			prepare:         func(f *fixture) { f.install(clashPackage+"@v1.0.0", "", model.KindMajor) },
			pkg:             projPackage,
			kind:            model.KindLatest,
			expectedErr:     isNameTaken("proj", clashPackage),
			expectedLinks:   map[string]string{"proj-v1": "proj@v1.0.0"},
			expectedManaged: []string{"proj@v1.0.0"},
		},
		"error-name-taken-by-unmanaged-binary": {
			prepare:       func(f *fixture) { f.addUnmanaged("proj", clashPackage, "v1.0.0") },
			pkg:           projPackage,
			kind:          model.KindLatest,
			expectedErr:   isNameTaken(exe("proj"), clashPackage),
			expectedLinks: map[string]string{"proj": ""},
		},
		"error-name-taken-by-file": {
			prepare:       func(f *fixture) { f.writeFile(f.linkPath("proj"), "script") },
			pkg:           projPackage,
			kind:          model.KindLatest,
			expectedErr:   isNameTaken(exe("proj"), ""),
			expectedLinks: map[string]string{"proj": ""},
		},
		"error-link-used-by-same-command": {
			prepare: func(f *fixture) {
				pkg := model.NewPackage(projPackage + "@v1.0.0")
				_, err := f.manager.InstallPackage(f.t.Context(), pkg, "", model.KindLatest, nil, ignoreProgress)
				require.NoError(f.t, err)
			},
			pkg:  projPackage,
			kind: model.KindLatest,
			expectedErr: func(t require.TestingT, err error, _ ...any) {
				require.Equal(t, &manager.LinkConflictError{Link: exe("proj")}, err)
			},
			expectedLinks:   map[string]string{"proj": "proj@v1.0.0"},
			expectedManaged: []string{"proj@v1.0.0"},
		},
		"error-unreadable-state": {
			prepare:       (*fixture).breakState,
			pkg:           projPackage,
			kind:          model.KindLatest,
			expectedErr:   isStateError,
			expectedLinks: map[string]string{},
		},
		"error-move": {
			prepare: func(f *fixture) {
				f.install(projPackage+"@v1.0.0", "", model.KindLatest)
				f.fs.failPath = f.managedPath("proj@v1.2.0")
			},
			pkg:             projPackage,
			kind:            model.KindLatest,
			expectedErr:     isError(errFileSystem),
			expectedLinks:   map[string]string{"proj": "proj@v1.0.0"},
			expectedManaged: []string{"proj@v1.0.0"},
		},
		"error-link": {
			prepare: func(f *fixture) {
				f.install(projPackage+"@v1.0.0", "", model.KindLatest)
				f.fs.failPath = f.linkPath("proj")
			},
			pkg:             projPackage,
			kind:            model.KindLatest,
			expectedErr:     isError(errFileSystem),
			expectedLinks:   map[string]string{"proj": "proj@v1.0.0"},
			expectedManaged: []string{"proj@v1.0.0", "proj@v1.2.0"},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			if tc.prepare != nil {
				tc.prepare(f)
			}

			_, err := f.manager.InstallPackage(
				t.Context(),
				model.NewPackage(tc.pkg),
				tc.name,
				tc.kind,
				nil,
				ignoreProgress,
			)
			tc.expectedErr(t, err)

			f.assertLinks(tc.expectedLinks)
			f.assertManaged(tc.expectedManaged...)
			if err == nil {
				dirs, dirsErr := f.state.BinDirs()
				require.NoError(t, dirsErr)
				assert.Equal(t, []string{f.workspace.GoBinPath()}, dirs)
			}
		})
	}
}

// Two processes must not install different packages with the same name.
func TestGoBinaryManager_InstallPackage_Concurrent(t *testing.T) {
	t.Parallel()

	for range 20 {
		f := newFixture(t)
		errs := make([]error, 2)

		var group sync.WaitGroup
		for i, pkg := range []string{projPackage, clashPackage + "@v1.0.0"} {
			process := f.newProcess()
			group.Go(func() {
				_, errs[i] = process.InstallPackage(
					t.Context(), model.NewPackage(pkg), "", model.KindLatest, nil, ignoreProgress,
				)
			})
		}
		group.Wait()

		failed := slices.DeleteFunc(errs, func(err error) bool { return err == nil })
		require.Len(t, failed, 1)

		var nameErr *manager.NameTakenError
		require.ErrorAs(t, failed[0], &nameErr)
		assert.Len(t, f.fileNames(f.workspace.InternalBinPath()), 1)
	}
}

// Every command that changes files must take the lock, so it fails without it.
func TestGoBinaryManager_Lock(t *testing.T) {
	t.Parallel()

	cases := map[string]func(f *fixture) error{
		"install": func(f *fixture) error {
			_, err := f.manager.InstallPackage(
				f.t.Context(), model.NewPackage(projPackage), "", model.KindLatest, nil, ignoreProgress,
			)
			return err
		},
		"migrate": func(f *fixture) error {
			_, err := f.manager.MigrateBinary(f.linkPath("tool"), false)
			return err
		},
		"pin": func(f *fixture) error {
			_, err := f.manager.PinBinary(binary("proj"), model.KindMajor)
			return err
		},
		"prune": func(f *fixture) error { return f.manager.PruneBinary(f.managedPath("proj@v1.0.0")) },
		"rebuild": func(f *fixture) error {
			_, err := f.manager.RebuildBinary(f.t.Context(), f.linkPath("proj"), ignoreProgress)
			return err
		},
		"uninstall": func(f *fixture) error {
			_, err := f.manager.UninstallBinary(binary("proj"))
			return err
		},
		"upgrade": func(f *fixture) error {
			_, err := f.manager.UpgradeBinary(f.t.Context(), f.linkPath("proj"), false, ignoreProgress)
			return err
		},
	}

	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.install(projPackage+"@v1.0.0", "", model.KindLatest)
			f.addManaged("proj@v1.1.0")
			f.addUnmanaged("tool", "example.com/tool", "v1.0.0")

			// The lock file cannot be created in a missing directory.
			lockPath := filepath.Join(f.workspace.InternalBasePath(), "lock")
			require.NoError(t, os.Remove(lockPath))
			require.NoError(t, os.Symlink(filepath.Join(t.TempDir(), "missing", "lock"), lockPath))

			require.ErrorContains(t, run(f), "locking "+lockPath)

			f.assertLinks(map[string]string{"proj": "proj@v1.0.0", "tool": ""})
			f.assertManaged("proj@v1.0.0", "proj@v1.1.0")
		})
	}
}

func TestGoBinaryManager_MigrateBinary(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		prepare         func(f *fixture)
		link            string
		dryRun          bool
		expectedErr     require.ErrorAssertionFunc
		expectedLinks   map[string]string
		expectedManaged []string
	}{
		"success": {
			prepare:         func(f *fixture) { f.addUnmanaged("proj", projPackage, "v1.0.0") },
			link:            "proj",
			expectedErr:     require.NoError,
			expectedLinks:   map[string]string{"proj": "proj@v1.0.0"},
			expectedManaged: []string{"proj@v1.0.0"},
		},
		"success-name-with-dots": {
			prepare:         func(f *fixture) { f.addUnmanaged("proj1.2.3", projPackage, "v1.0.0") },
			link:            "proj1.2.3",
			expectedErr:     require.NoError,
			expectedLinks:   map[string]string{"proj1.2.3": "proj1.2.3@v1.0.0"},
			expectedManaged: []string{"proj1.2.3@v1.0.0"},
		},
		"success-unreadable-managed-binary": {
			prepare: func(f *fixture) {
				f.writeFile(f.managedPath("proj@v0.9.0"), "MZ")
				f.addUnmanaged("proj", projPackage, "v1.0.0")
			},
			link:            "proj",
			expectedErr:     require.NoError,
			expectedLinks:   map[string]string{"proj": "proj@v1.0.0"},
			expectedManaged: []string{"proj@v0.9.0", "proj@v1.0.0"},
		},
		"success-dry-run": {
			prepare:       func(f *fixture) { f.addUnmanaged("proj", projPackage, "v1.0.0") },
			link:          "proj",
			dryRun:        true,
			expectedErr:   require.NoError,
			expectedLinks: map[string]string{"proj": ""},
		},
		"error-dry-run-name-taken": {
			prepare: func(f *fixture) {
				f.install(clashPackage+"@v1.0.0", "", model.KindMajor)
				f.addUnmanaged("proj", projPackage, "v1.0.0")
			},
			link:            "proj",
			dryRun:          true,
			expectedErr:     isNameTaken("proj", clashPackage),
			expectedLinks:   map[string]string{"proj": "", "proj-v1": "proj@v1.0.0"},
			expectedManaged: []string{"proj@v1.0.0"},
		},
		"error-already-managed": {
			prepare:         func(f *fixture) { f.install(projPackage+"@v1.0.0", "", model.KindLatest) },
			link:            "proj",
			expectedErr:     isError(manager.ErrBinaryAlreadyManaged),
			expectedLinks:   map[string]string{"proj": "proj@v1.0.0"},
			expectedManaged: []string{"proj@v1.0.0"},
		},
		"error-not-found": {
			prepare:       func(*fixture) {},
			link:          "proj",
			expectedErr:   isError(toolchain.ErrBinaryNotFound),
			expectedLinks: map[string]string{},
		},
		"error-name-taken": {
			prepare: func(f *fixture) {
				f.install(clashPackage+"@v1.0.0", "", model.KindMajor)
				f.addUnmanaged("proj", projPackage, "v1.0.0")
			},
			link:            "proj",
			expectedErr:     isNameTaken("proj", clashPackage),
			expectedLinks:   map[string]string{"proj": "", "proj-v1": "proj@v1.0.0"},
			expectedManaged: []string{"proj@v1.0.0"},
		},
		"error-unreadable-state": {
			prepare: func(f *fixture) {
				f.addUnmanaged("proj", projPackage, "v1.0.0")
				f.breakState()
			},
			link:          "proj",
			expectedErr:   isStateError,
			expectedLinks: map[string]string{"proj": ""},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			tc.prepare(f)

			bin, err := f.manager.MigrateBinary(f.linkPath(tc.link), tc.dryRun)
			tc.expectedErr(t, err)
			if err == nil {
				assert.Equal(t, binary(tc.link+"@v1.0.0"), bin)
			}

			f.assertLinks(tc.expectedLinks)
			f.assertManaged(tc.expectedManaged...)
		})
	}
}

func TestGoBinaryManager_PinBinary(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		prepare       func(f *fixture)
		bin           string
		kind          model.Kind
		expectedErr   require.ErrorAssertionFunc
		expectedLinks map[string]string
	}{
		"success-latest": {
			bin:           "proj",
			kind:          model.KindLatest,
			expectedErr:   require.NoError,
			expectedLinks: map[string]string{"proj": "proj@v2.2.0"},
		},
		"success-latest-as-major": {
			bin:           "proj",
			kind:          model.KindMajor,
			expectedErr:   require.NoError,
			expectedLinks: map[string]string{"proj-v2": "proj@v2.2.0"},
		},
		"success-latest-as-minor": {
			bin:           "proj",
			kind:          model.KindMinor,
			expectedErr:   require.NoError,
			expectedLinks: map[string]string{"proj-v2.2": "proj@v2.2.0"},
		},
		"success-major-version": {
			bin:           "proj@v1",
			kind:          model.KindLatest,
			expectedErr:   require.NoError,
			expectedLinks: map[string]string{"proj": "proj@v1.3.1"},
		},
		"success-minor-version": {
			bin:           "proj@v1.2",
			kind:          model.KindLatest,
			expectedErr:   require.NoError,
			expectedLinks: map[string]string{"proj": "proj@v1.2.0"},
		},
		"success-patch-version": {
			bin:           "proj@v1.3.0",
			kind:          model.KindMinor,
			expectedErr:   require.NoError,
			expectedLinks: map[string]string{"proj-v1.3": "proj@v1.3.0"},
		},
		"success-version-before-module-moved": {
			prepare: func(f *fixture) {
				f.install(movedPackage+"@v1.0.0", "", model.KindLatest)
				_, err := f.newManager().UpgradeBinary(f.t.Context(), f.linkPath("moved"), false, ignoreProgress)
				require.NoError(f.t, err)
			},
			bin:           "moved@v1.0.0",
			kind:          model.KindLatest,
			expectedErr:   require.NoError,
			expectedLinks: map[string]string{"moved": "moved@v1.0.0"},
		},
		"error-not-found": {
			bin:           "proj@v3",
			kind:          model.KindLatest,
			expectedErr:   isError(toolchain.ErrBinaryNotFound),
			expectedLinks: map[string]string{},
		},
		"error-name-taken": {
			prepare:       func(f *fixture) { f.addUnmanaged("proj", clashPackage, "v1.0.0") },
			bin:           "proj",
			kind:          model.KindLatest,
			expectedErr:   isNameTaken(exe("proj"), clashPackage),
			expectedLinks: map[string]string{"proj": ""},
		},
		"error-unreadable-state": {
			prepare:       (*fixture).breakState,
			bin:           "proj",
			kind:          model.KindLatest,
			expectedErr:   isStateError,
			expectedLinks: map[string]string{},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.addManaged("proj@v0.4.0", "proj@v1.2.0", "proj@v1.3.0", "proj@v1.3.1", "proj@v2.2.0", "proj3@v3.0.0")
			if tc.prepare != nil {
				tc.prepare(f)
			}

			bin, err := f.manager.PinBinary(binary(tc.bin), tc.kind)
			tc.expectedErr(t, err)

			f.assertLinks(tc.expectedLinks)
			if err == nil {
				assert.Contains(t, slices.Collect(maps.Values(tc.expectedLinks)), bin.Name+"@"+bin.Version.String())

				dirs, dirsErr := f.state.BinDirs()
				require.NoError(t, dirsErr)
				assert.Equal(t, []string{f.workspace.GoBinPath()}, dirs)
			}
		})
	}
}

func TestGoBinaryManager_PruneBinary(t *testing.T) {
	t.Parallel()

	all := []string{"proj@v1.0.0", "proj@v1.1.0"}

	cases := map[string]struct {
		prepare         func(f *fixture)
		bin             string
		expectedErr     require.ErrorAssertionFunc
		expectedManaged []string
	}{
		"success": {
			bin:             "proj@v1.1.0",
			expectedErr:     require.NoError,
			expectedManaged: []string{"proj@v1.0.0"},
		},
		"error-pinned": {
			bin:             "proj@v1.0.0",
			expectedErr:     isError(manager.ErrBinaryPinned),
			expectedManaged: all,
		},
		"error-not-found": {
			bin:             "missing",
			expectedErr:     isError(toolchain.ErrBinaryNotFound),
			expectedManaged: all,
		},
		"error-unreadable-state": {
			prepare:         (*fixture).breakState,
			bin:             "proj@v1.1.0",
			expectedErr:     isStateError,
			expectedManaged: all,
		},
		"error-remove": {
			prepare:         func(f *fixture) { f.fs.failPath = f.managedPath("proj@v1.1.0") },
			bin:             "proj@v1.1.0",
			expectedErr:     isError(errFileSystem),
			expectedManaged: all,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.install(projPackage+"@v1.0.0", "", model.KindLatest)
			f.addManaged("proj@v1.1.0")
			if tc.prepare != nil {
				tc.prepare(f)
			}

			tc.expectedErr(t, f.manager.PruneBinary(f.managedPath(tc.bin)))

			f.assertManaged(tc.expectedManaged...)
			f.assertLinks(map[string]string{"proj": "proj@v1.0.0"})
		})
	}
}

func TestGoBinaryManager_CheckDownloadable(t *testing.T) {
	t.Parallel()

	const commit = "v1.0.1-0.20261230174559-af6aedc722f0"

	cases := map[string]struct {
		version     string
		sum         string
		pushed      bool
		replaced    bool
		expectedErr error
	}{
		"success-released":      {version: "v1.0.0", sum: "h1:sum"},
		"success-pushed-commit": {version: commit, pushed: true},
		"error-not-pushed":      {version: commit, expectedErr: manager.ErrCommitNotAvailable},
		"error-dirty":           {version: commit + "+dirty", pushed: true, expectedErr: manager.ErrLocalBuild},
		"error-dirty-incompatible": {
			version: "v2.0.0+incompatible.dirty", pushed: true, expectedErr: manager.ErrLocalBuild,
		},
		"error-unknown-commit":   {version: "(devel)", pushed: true, expectedErr: manager.ErrLocalBuild},
		"error-replaced-modules": {version: commit, pushed: true, replaced: true, expectedErr: manager.ErrLocalBuild},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			module := model.NewModule(projModule, model.NewVersion(tc.version))
			f := newFixture(t)
			f.toolchain.latest = map[string]model.Module{}
			if tc.pushed {
				f.toolchain.latest[module.String()] = module
			}

			err := f.manager.CheckDownloadable(t.Context(), model.BinaryInfo{
				Module: module, ModuleSum: tc.sum, HasReplacedModules: tc.replaced,
			})
			assert.ErrorIs(t, err, tc.expectedErr)
		})
	}
}

func TestGoBinaryManager_RebuildBinary(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		prepare          func(f *fixture)
		link             string
		expectedErr      error
		expectedInstalls []string
		expectedLinks    map[string]string
	}{
		"success-newer-version-available": {
			prepare:          func(f *fixture) { f.install(projPackage+"@v1.0.0", "", model.KindLatest) },
			link:             "proj",
			expectedInstalls: []string{projPackage + "@v1.0.0"},
			expectedLinks:    map[string]string{"proj": "proj@v1.0.0"},
		},
		"success-newer-than-latest": {
			prepare:          func(f *fixture) { f.install(projPackage+"@v1.3.0-rc.1", "", model.KindLatest) },
			link:             "proj",
			expectedInstalls: []string{projPackage + "@v1.3.0-rc.1"},
			expectedLinks:    map[string]string{"proj": "proj@v1.3.0-rc.1"},
		},
		"success-custom-name-and-kind": {
			prepare:          func(f *fixture) { f.install(projPackage+"@v1.0.0", "custom", model.KindMajor) },
			link:             "custom-v1",
			expectedInstalls: []string{projPackage + "@v1.0.0"},
			expectedLinks:    map[string]string{"custom-v1": "custom@v1.0.0"},
		},
		"success-build-tags": {
			prepare: func(f *fixture) {
				f.install(projPackage+"@v1.0.0", "", model.KindLatest)
				f.toolchain.settings = []debug.BuildSetting{{Key: "-tags", Value: "sqlite,json"}}
			},
			link:             "proj",
			expectedInstalls: []string{projPackage + "@v1.0.0 -tags=sqlite,json"},
			expectedLinks:    map[string]string{"proj": "proj@v1.0.0"},
		},
		"success-unmanaged": {
			prepare:          func(f *fixture) { f.addUnmanaged("proj", projPackage, "v1.0.0") },
			link:             "proj",
			expectedInstalls: []string{projPackage + "@v1.0.0"},
			expectedLinks:    map[string]string{"proj": "proj@v1.0.0"},
		},
		"success-local-build-pushed": {
			prepare: func(f *fixture) {
				f.writeFile(f.linkPath("proj"), binaryContent(projPackage, "v1.0.0", ""))
				f.toolchain.latest = map[string]model.Module{
					projModule + "@v1.0.0": model.NewModule(projModule, "v1.0.0"),
				}
			},
			link:             "proj",
			expectedInstalls: []string{projPackage + "@v1.0.0"},
			expectedLinks:    map[string]string{"proj": "proj@v1.0.0"},
		},
		"error-local-build": {
			prepare: func(f *fixture) {
				f.writeFile(f.linkPath("proj"), binaryContent(projPackage, "v1.2.0+dirty", ""))
			},
			link:          "proj",
			expectedErr:   manager.ErrLocalBuild,
			expectedLinks: map[string]string{"proj": ""},
		},
		"error-not-found": {
			prepare:       func(*fixture) {},
			link:          "proj",
			expectedErr:   toolchain.ErrBinaryNotFound,
			expectedLinks: map[string]string{},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			tc.prepare(f)

			_, err := f.manager.RebuildBinary(t.Context(), f.linkPath(tc.link), ignoreProgress)
			require.ErrorIs(t, err, tc.expectedErr)

			assert.Equal(t, tc.expectedInstalls, f.toolchain.installs)
			f.assertLinks(tc.expectedLinks)
		})
	}
}

func TestGoBinaryManager_UninstallBinary(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		prepare       func(f *fixture)
		bin           string
		expectedKept  model.Binary
		expectedErr   require.ErrorAssertionFunc
		expectedLinks map[string]string
	}{
		"success-managed": {
			bin:           "proj",
			expectedKept:  binary("proj@v1.0.0"),
			expectedErr:   require.NoError,
			expectedLinks: map[string]string{"tool": ""},
		},
		"success-unmanaged": {
			bin:           "tool",
			expectedErr:   require.NoError,
			expectedLinks: map[string]string{"proj": "proj@v1.0.0"},
		},
		"error-not-found": {
			bin:           "missing",
			expectedErr:   isError(os.ErrNotExist),
			expectedLinks: map[string]string{"proj": "proj@v1.0.0", "tool": ""},
		},
		"error-remove": {
			prepare:       func(f *fixture) { f.fs.failPath = f.linkPath("tool") },
			bin:           "tool",
			expectedErr:   isError(errFileSystem),
			expectedLinks: map[string]string{"proj": "proj@v1.0.0", "tool": ""},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.install(projPackage+"@v1.0.0", "", model.KindLatest)
			f.addUnmanaged("tool", "example.com/tool", "v1.0.0")
			if tc.prepare != nil {
				tc.prepare(f)
			}

			kept, err := f.manager.UninstallBinary(binary(tc.bin))
			tc.expectedErr(t, err)
			assert.Equal(t, tc.expectedKept, kept)

			f.assertLinks(tc.expectedLinks)
			f.assertManaged("proj@v1.0.0")
		})
	}
}

func TestGoBinaryManager_UpgradeBinary(t *testing.T) {
	t.Parallel()

	installed := func(version, name string, kind model.Kind) func(f *fixture) {
		return func(f *fixture) { f.install(projPackage+"@"+version, name, kind) }
	}
	unmanaged := func(name string) func(f *fixture) {
		return func(f *fixture) { f.addUnmanaged(name, projPackage, "v1.0.0") }
	}
	localBuild := func(pkg, version string) func(f *fixture) {
		return func(f *fixture) { f.writeFile(f.linkPath("proj"), binaryContent(pkg, version, "")) }
	}

	cases := map[string]struct {
		prepare          func(f *fixture)
		link             string
		major            bool
		expectedErr      require.ErrorAssertionFunc
		expectedInstalls []string
		expectedLinks    map[string]string
	}{
		"success-up-to-date": {
			prepare:       installed("v1.2.0", "", model.KindLatest),
			link:          "proj",
			expectedErr:   require.NoError,
			expectedLinks: map[string]string{"proj": "proj@v1.2.0"},
		},
		"success-minor": {
			prepare:          installed("v1.0.0", "", model.KindLatest),
			link:             "proj",
			expectedErr:      require.NoError,
			expectedInstalls: []string{projPackage + "@v1.2.0"},
			expectedLinks:    map[string]string{"proj": "proj@v1.2.0"},
		},
		"success-major": {
			prepare:          installed("v1.0.0", "", model.KindLatest),
			link:             "proj",
			major:            true,
			expectedErr:      require.NoError,
			expectedInstalls: []string{projModule + "/v2/cmd/proj@v2.0.0"},
			expectedLinks:    map[string]string{"proj": "proj@v2.0.0"},
		},
		"success-pinned-major": {
			prepare:          installed("v1.0.0", "", model.KindMajor),
			link:             "proj-v1",
			major:            true,
			expectedErr:      require.NoError,
			expectedInstalls: []string{projPackage + "@v1.2.0"},
			expectedLinks:    map[string]string{"proj-v1": "proj@v1.2.0"},
		},
		"success-pinned-minor": {
			prepare:          installed("v1.0.0", "", model.KindMinor),
			link:             "proj-v1.0",
			major:            true,
			expectedErr:      require.NoError,
			expectedInstalls: []string{projPackage + "@v1.0.5"},
			expectedLinks:    map[string]string{"proj-v1.0": "proj@v1.0.5"},
		},
		"success-custom-name": {
			prepare:          installed("v1.0.0", "custom", model.KindMajor),
			link:             "custom-v1",
			expectedErr:      require.NoError,
			expectedInstalls: []string{projPackage + "@v1.2.0"},
			expectedLinks:    map[string]string{"custom-v1": "custom@v1.2.0"},
		},
		"success-build-tags": {
			prepare: func(f *fixture) {
				f.install(projPackage+"@v1.0.0", "", model.KindLatest)
				f.toolchain.settings = []debug.BuildSetting{{Key: "-tags", Value: "sqlite,json"}}
			},
			link:             "proj",
			expectedErr:      require.NoError,
			expectedInstalls: []string{projPackage + "@v1.2.0 -tags=sqlite,json"},
			expectedLinks:    map[string]string{"proj": "proj@v1.2.0"},
		},
		"success-moved-module": {
			prepare:          func(f *fixture) { f.install(movedPackage+"@v1.0.0", "", model.KindLatest) },
			link:             "moved",
			expectedErr:      require.NoError,
			expectedInstalls: []string{"example.com/after/cmd/moved@v1.1.0"},
			expectedLinks:    map[string]string{"moved": "moved@v1.1.0"},
		},
		"success-unmanaged": {
			prepare:          unmanaged("proj"),
			link:             "proj",
			expectedErr:      require.NoError,
			expectedInstalls: []string{projPackage + "@v1.2.0"},
			expectedLinks:    map[string]string{"proj": "proj@v1.2.0"},
		},
		"success-unmanaged-renamed": {
			prepare:          unmanaged("renamed"),
			link:             "renamed",
			expectedErr:      require.NoError,
			expectedInstalls: []string{projPackage + "@v1.2.0"},
			expectedLinks:    map[string]string{"renamed": "renamed@v1.2.0"},
		},
		"success-unmanaged-pinned-major": {
			prepare:          unmanaged("proj-v1"),
			link:             "proj-v1",
			expectedErr:      require.NoError,
			expectedInstalls: []string{projPackage + "@v1.2.0"},
			expectedLinks:    map[string]string{"proj-v1": "proj@v1.2.0"},
		},
		"success-local-build-up-to-date": {
			prepare:       localBuild(projPackage, "v1.2.0+dirty"),
			link:          "proj",
			expectedErr:   require.NoError,
			expectedLinks: map[string]string{"proj": ""},
		},
		"error-unpublished-module": {
			prepare:       localBuild("example.com/local", "(devel)"),
			link:          "proj",
			expectedErr:   isError(toolchain.ErrModuleNotFound),
			expectedLinks: map[string]string{"proj": ""},
		},
		"error-not-found": {
			prepare:       func(*fixture) {},
			link:          "missing",
			expectedErr:   isError(toolchain.ErrBinaryNotFound),
			expectedLinks: map[string]string{},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			tc.prepare(f)

			var statuses []string
			info, err := f.manager.UpgradeBinary(t.Context(), f.linkPath(tc.link), tc.major, func(status string) {
				statuses = append(statuses, status)
			})
			tc.expectedErr(t, err)

			expectedStatuses := []string{"checking for updates"}
			if len(tc.expectedInstalls) > 0 {
				expectedStatuses = append(expectedStatuses, info.VersionChange()+"  installing")
			}
			assert.Equal(t, expectedStatuses, statuses)

			assert.Equal(t, tc.expectedInstalls, f.toolchain.installs)
			f.assertLinks(tc.expectedLinks)
		})
	}
}

// fakeToolchain is a toolchain where a binary is a text file with its package,
// module, version and checksum.
type fakeToolchain struct {
	toolchain.Toolchain

	// latest holds the module that each module query resolves to.
	latest map[string]model.Module
	// installs holds the packages installed so far, with their build tags.
	installs   []string
	installErr error
	// settings holds the build settings of all binaries.
	settings []debug.BuildSetting
	// deps holds the dependencies of all binaries.
	deps []*debug.Module
	// latestErrs holds the errors of module queries.
	latestErrs map[string]error
	moduleInfo model.ModuleInfo
	moduleErr  error
	vulns      []model.Vulnerability
	vulnErr    error
}

func (f *fakeToolchain) BuildInfo(path string) (*buildinfo.BuildInfo, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, toolchain.ErrBinaryNotFound
	} else if err != nil {
		return nil, err
	}

	fields := strings.Fields(string(content))
	if len(fields) < 4 {
		return nil, toolchain.ErrBinaryBuiltWithoutGoModules
	}

	info := &buildinfo.BuildInfo{
		GoVersion: "go1.27.0",
		Path:      fields[1],
		Main:      debug.Module{Path: fields[2], Version: fields[3]},
		Settings:  f.settings,
		Deps:      f.deps,
	}
	if len(fields) > 4 {
		info.Main.Sum = fields[4]
	}

	return info, nil
}

func (f *fakeToolchain) LatestModuleVersion(_ context.Context, mod model.Module) (model.Module, error) {
	if err := f.latestErrs[mod.String()]; err != nil {
		return model.Module{}, err
	}

	latest, ok := f.latest[mod.String()]
	if !ok {
		return model.Module{}, toolchain.ErrModuleNotFound
	}

	return latest, nil
}

func (f *fakeToolchain) Install(
	_ context.Context, path string, pkg model.Package, tags model.Tags, _ bool, _ func(string),
) error {
	if f.installErr != nil {
		return f.installErr
	}

	install := pkg.String()
	if len(tags) > 0 {
		install += " -tags=" + tags.String()
	}
	f.installs = append(f.installs, install)
	version := pkg.Version.String()
	if latest, ok := f.latest[moduleOf(pkg.Path)+"@"+version]; ok {
		version = latest.Version.String()
	}

	content := binaryContent(pkg.Path, version, "h1:sum")

	return os.WriteFile(filepath.Join(path, exe(pkg.BinaryName())), []byte(content), 0700)
}

func (f *fakeToolchain) ModuleInfo(context.Context, model.Module) (model.ModuleInfo, error) {
	return f.moduleInfo, f.moduleErr
}

func (f *fakeToolchain) VulnCheck(context.Context, string) ([]model.Vulnerability, error) {
	return f.vulns, f.vulnErr
}

// fakeRuntime is the current runtime with a fixed version and platform.
type fakeRuntime struct{ system.Runtime }

func (fakeRuntime) Platform() string { return "linux/amd64" }

// failingFileSystem is a file system where creating or removing failPath fails.
type failingFileSystem struct {
	system.FileSystem

	failPath string
	// locations holds the paths of every binary in PATH.
	locations []string
}

func (f *failingFileSystem) LocateBinaryInPath(string) []string {
	return f.locations
}

func (f *failingFileSystem) Move(src, dst string) error {
	if dst == f.failPath {
		return errFileSystem
	}

	return f.FileSystem.Move(src, dst)
}

func (f *failingFileSystem) ReplaceSymlink(src, dst string) error {
	if dst == f.failPath {
		return errFileSystem
	}

	return f.FileSystem.ReplaceSymlink(src, dst)
}

func (f *failingFileSystem) Remove(path string) error {
	if path == f.failPath {
		return errFileSystem
	}

	return f.FileSystem.Remove(path)
}

// fixture is a manager that works on temporary directories.
type fixture struct {
	t         *testing.T
	manager   *manager.GoBinaryManager
	fs        *failingFileSystem
	toolchain *fakeToolchain
	workspace system.Workspace
	state     *state.Store
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	home := t.TempDir()
	env := systemmocks.NewEnvironment(t)
	env.EXPECT().UserHomeDir().Return(home, nil).Once()

	fs := &failingFileSystem{FileSystem: system.NewFileSystem()}
	workspace, err := system.NewWorkspace(env, system.GoEnv{}, fs, system.NewRuntime("go1.27.0"))
	require.NoError(t, err)
	require.NoError(t, workspace.Initialize())
	require.NoError(t, os.MkdirAll(workspace.GoBinPath(), 0700))

	f := &fixture{
		t:  t,
		fs: fs,
		toolchain: &fakeToolchain{latest: map[string]model.Module{
			projModule + "@latest":      model.NewModule(projModule, model.NewVersion("v1.2.0")),
			projModule + "@v1":          model.NewModule(projModule, model.NewVersion("v1.2.0")),
			projModule + "@v1.0":        model.NewModule(projModule, model.NewVersion("v1.0.5")),
			projModule + "/v2@latest":   model.NewModule(projModule+"/v2", model.NewVersion("v2.0.0")),
			"example.com/before@latest": model.NewModule("example.com/after", model.NewVersion("v1.1.0")),
		}},
		workspace: workspace,
		state:     state.NewStore(workspace.StatePath()),
	}
	f.manager = f.newManager()

	return f
}

// newManager returns another manager on the same directories. Each command runs
// in its own process, with a new manager.
func (f *fixture) newManager() *manager.GoBinaryManager {
	return manager.NewGoBinaryManager(
		f.fs,
		fakeRuntime{system.NewRuntime("go1.27.0")},
		f.toolchain,
		f.workspace,
		f.state,
	)
}

// newProcess returns a manager that can run at the same time as others.
func (f *fixture) newProcess() *manager.GoBinaryManager {
	other := *f
	fake := *f.toolchain
	other.toolchain = &fake

	return other.newManager()
}

// install installs a package, as an earlier command.
func (f *fixture) install(pkg, name string, kind model.Kind) {
	f.t.Helper()

	_, err := f.newManager().InstallPackage(f.t.Context(), model.NewPackage(pkg), name, kind, nil, ignoreProgress)
	require.NoError(f.t, err)
	f.toolchain.installs = nil
}

// addManaged adds binaries to the internal binary directory, without any link.
func (f *fixture) addManaged(names ...string) {
	f.t.Helper()

	for _, name := range names {
		_, version, _ := strings.Cut(name, "@")
		f.writeFile(f.managedPath(name), binaryContent(projPackage, version, "h1:sum"))
	}
}

// addUnmanaged adds a binary to the Go binary directory, like go install.
func (f *fixture) addUnmanaged(name, pkg, version string) {
	f.t.Helper()

	f.writeFile(f.linkPath(name), binaryContent(pkg, version, "h1:sum"))
}

// breakState makes the state file unreadable.
func (f *fixture) breakState() {
	f.t.Helper()

	f.writeFile(f.workspace.StatePath(), "invalid")
}

func (f *fixture) writeFile(path, content string) {
	f.t.Helper()

	require.NoError(f.t, os.WriteFile(path, []byte(content), 0700))
}

// linkPath returns the path of a name in the Go binary directory.
func (f *fixture) linkPath(name string) string {
	return filepath.Join(f.workspace.GoBinPath(), exe(name))
}

// managedPath returns the path of a name in the internal binary directory.
func (f *fixture) managedPath(name string) string {
	return filepath.Join(f.workspace.InternalBinPath(), exe(name))
}

// assertLinks checks the entries of the Go binary directory and the name of
// their link target, which is empty for regular files.
func (f *fixture) assertLinks(expected map[string]string) {
	f.t.Helper()

	links := map[string]string{}
	for _, name := range f.fileNames(f.workspace.GoBinPath()) {
		target, err := os.Readlink(f.linkPath(name))
		if err == nil {
			target = strings.TrimSuffix(filepath.Base(target), exe(""))
		}
		links[name] = target
	}
	assert.Equal(f.t, expected, links)
}

// assertManaged checks the names in the internal binary directory, and that no
// temporary files are left.
func (f *fixture) assertManaged(expected ...string) {
	f.t.Helper()

	assert.ElementsMatch(f.t, expected, f.fileNames(f.workspace.InternalBinPath()))
	assert.Empty(f.t, f.fileNames(f.workspace.InternalTempPath()))
}

func (f *fixture) fileNames(dir string) []string {
	f.t.Helper()

	entries, err := os.ReadDir(dir)
	require.NoError(f.t, err)

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, strings.TrimSuffix(entry.Name(), exe("")))
	}

	return names
}

// isError checks that an error is the given one, or wraps it.
func isError(target error) require.ErrorAssertionFunc {
	return func(t require.TestingT, err error, args ...any) {
		require.ErrorIs(t, err, target, args...)
	}
}

// isNameTaken checks that a name is used by the given package.
func isNameTaken(name, pkg string) require.ErrorAssertionFunc {
	return func(t require.TestingT, err error, args ...any) {
		require.Equal(t, &manager.NameTakenError{Name: name, Package: pkg}, err, args...)
	}
}

// isStateError checks that an error mentions the state file.
func isStateError(t require.TestingT, err error, args ...any) {
	require.ErrorContains(t, err, "state.json", args...)
}

func binary(name string) model.Binary {
	return model.NewBinaryFromString(exe(name))
}

// binaryContent returns the content of a fake binary. The first field makes it
// an executable for gobin on Windows.
func binaryContent(pkg, version, sum string) string {
	return strings.Join([]string{"MZ", pkg, moduleOf(pkg), version, sum}, " ")
}

// moduleOf returns the module path of a package.
func moduleOf(pkg string) string {
	modulePath, _, _ := strings.Cut(pkg, "/cmd/")
	return modulePath
}

func exe(name string) string {
	if runtime.GOOS == system.OSWindows {
		return name + ".exe"
	}

	return name
}

// ignoreProgress is for tests that do not check the progress.
func ignoreProgress(string) {}
