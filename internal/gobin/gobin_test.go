package gobin_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/brunoribeiro127/gobin/internal/gobin"
	"github.com/brunoribeiro127/gobin/internal/manager"
	managermocks "github.com/brunoribeiro127/gobin/internal/manager/mocks"
	"github.com/brunoribeiro127/gobin/internal/model"
	"github.com/brunoribeiro127/gobin/internal/system"
	systemmocks "github.com/brunoribeiro127/gobin/internal/system/mocks"
	"github.com/brunoribeiro127/gobin/internal/toolchain"
)

var errUnexpected = errors.New("unexpected error")

// errorWriter is a writer that always fails.
type errorWriter struct{}

func (errorWriter) Write([]byte) (int, error) {
	return 0, errUnexpected
}

// blockingReader is a reader that never gets any input.
type blockingReader struct{}

func (blockingReader) Read([]byte) (int, error) {
	select {}
}

// syncBuffer is a buffer that can be read while the live lines are written.
type syncBuffer struct {
	mutex  sync.Mutex
	buffer bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	return b.buffer.Write(p)
}

func (b *syncBuffer) String() string {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	return b.buffer.String()
}

// TestMain turns off the logs, as without --verbose.
func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.DiscardHandler))
	m.Run()
}

func TestGobin_DiagnoseBinaries(t *testing.T) {
	t.Parallel()

	workspace := newWorkspace(t)
	goBinPath := workspace.GoBinPath()

	allIssues := model.BinaryDiagnostic{
		Name:             "tool1",
		Version:          "v1.0.0",
		NotInPath:        true,
		DuplicatesInPath: []string{"/home/user/go/bin/tool1", "/usr/local/bin/tool1"},
		IsNotManaged:     true,
		IsPseudoVersion:  true,
		Retracted:        "mock rationale",
		Deprecated:       "mock deprecated",
		Vulnerabilities: []model.Vulnerability{
			{ID: "GO-2025-3770", URL: "https://pkg.go.dev/vuln/GO-2025-3770"},
			{ID: "GO-2025-3771", URL: "https://pkg.go.dev/vuln/GO-2025-3771"},
			{ID: "GO-2025-3772", URL: "https://pkg.go.dev/vuln/GO-2025-3772"},
			{ID: "GO-2025-3773", URL: "https://pkg.go.dev/vuln/GO-2025-3773"},
		},
		HasUpgrade:    true,
		IsRebuildable: true,
	}
	allIssues.GoVersion.Actual, allIssues.GoVersion.Expected = "go1.24.5", "go1.23.11"
	allIssues.Platform.Actual, allIssues.Platform.Expected = "darwin/arm64", "linux/amd64"

	localBuild := model.BinaryDiagnostic{
		Name:            "tool3",
		IsOrphaned:      true,
		Vulnerabilities: allIssues.Vulnerabilities[:1],
	}
	localBuild.GoVersion = allIssues.GoVersion

	stdlibVuln := model.Vulnerability{ID: "GO-2026-6599", InStdlib: true}
	oldGo := model.BinaryDiagnostic{Name: "tool1", Vulnerabilities: []model.Vulnerability{stdlibVuln}}
	oldGo.GoVersion.Actual, oldGo.GoVersion.Expected = "go1.27.1", "go1.27.5"
	newGo := model.BinaryDiagnostic{Name: "tool2", Vulnerabilities: oldGo.Vulnerabilities, Retracted: "loses data"}
	newGo.GoVersion.Actual, newGo.GoVersion.Expected = "go1.27.5", "go1.27.5"
	otherModule := model.BinaryDiagnostic{Name: "tool3", Vulnerabilities: allIssues.Vulnerabilities[:1]}
	otherModule.GoVersion = oldGo.GoVersion
	oldGo.IsRebuildable, newGo.IsRebuildable, otherModule.IsRebuildable = true, true, true

	onProgress := mock.AnythingOfType("func(string)")
	upgrade := model.BinaryUpgradeInfo{
		BinaryInfo:         newBinaryInfo("tool1", "example.com/tool1", "v1.0.0"),
		LatestModule:       model.NewModule("example.com/tool1", model.NewVersion("v1.1.0")),
		IsUpgradeAvailable: true,
	}
	upgraded := model.BinaryDiagnostic{
		Name: "tool1", Version: "v1.1.0", Vulnerabilities: allIssues.Vulnerabilities[:1],
	}

	cases := map[string]struct {
		fix                     bool
		asJSON                  bool
		mockFix                 func(ctx context.Context, m *managermocks.BinaryManager)
		mockListBinariesErr     error
		callListBrokenLinks     bool
		mockListBrokenLinks     []string
		mockListBrokenLinksErr  error
		callGetSymlinkTarget    bool
		mockGetSymlinkTargetErr error
		mockDiagnostics         map[string]model.BinaryDiagnostic
		mockDiagnoseErrs        map[string]error
		writeErr                bool
		expectedErr             string
		expectedStdOut          string
	}{
		"success-all-issues": {
			callListBrokenLinks:  true,
			mockListBrokenLinks:  []string{filepath.Join(goBinPath, "broken")},
			callGetSymlinkTarget: true,
			mockDiagnostics: map[string]model.BinaryDiagnostic{
				"tool1": allIssues,
				"tool2": {Name: "tool2", NotBuiltWithGoModules: true},
				"tool3": localBuild,
				"tool4": {Name: "tool4", NotInPath: true},
			},
			mockDiagnoseErrs: map[string]error{"script": toolchain.ErrNotGoBinary},
			expectedStdOut: "✗ " + goBinPath + ` is not in PATH
✗ broken
    broken link     /target does not exist                   gobin uninstall broken
✗ tool1  v1.0.0
    duplicated      found more than once in PATH, the first one is used
                    /home/user/go/bin/tool1
                    /usr/local/bin/tool1
    not managed     gobin cannot switch its versions         gobin migrate tool1
    pseudo version  built from a commit, not from a release
    go version      built with go1.24.5, not go1.23.11
    platform        built for darwin/arm64, not linux/amd64  gobin rebuild tool1
    retracted       mock rationale                           gobin upgrade tool1
    deprecated      mock deprecated
    vulnerable      4 known vulnerabilities                  gobin upgrade tool1
                    GO-2025-3770, GO-2025-3771, GO-2025-3772 and 1 more (see all with --verbose)
✗ tool2
    no modules      built without Go modules (GO111MODULE=off)
✗ tool3
    local build     likely built from local source code
    go version      built with go1.24.5, not go1.23.11
    vulnerable      1 known vulnerability
                    GO-2025-3770

5 binaries checked, 4 with issues
`,
		},
		"success-no-newer-version": {
			callListBrokenLinks: true,
			mockDiagnostics: map[string]model.BinaryDiagnostic{
				"tool1": oldGo,
				"tool2": newGo,
				"tool3": otherModule,
			},
			expectedStdOut: `✗ tool1
    go version  built with go1.27.1, not go1.27.5  gobin rebuild tool1
    vulnerable  1 known vulnerability              gobin rebuild tool1
                GO-2026-6599
✗ tool2
    retracted   loses data
    vulnerable  1 known vulnerability
                GO-2026-6599
✗ tool3
    go version  built with go1.27.1, not go1.27.5  gobin rebuild tool3
    vulnerable  1 known vulnerability
                GO-2025-3770

3 binaries checked, 3 with issues
`,
		},
		"success-json": {
			asJSON:              true,
			callListBrokenLinks: true,
			mockDiagnostics: map[string]model.BinaryDiagnostic{
				"tool1": {
					HasUpgrade:       true,
					Name:             "tool1",
					Version:          "v1.0.0",
					NotInPath:        true,
					DuplicatesInPath: allIssues.DuplicatesInPath,
					Vulnerabilities:  allIssues.Vulnerabilities[:1],
				},
				"tool2": {Name: "tool2"},
			},
			expectedStdOut: `[
  {
    "name": "tool1",
    "version": "v1.0.0",
    "issues": [
      {
        "type": "not-in-path",
        "details": "its directory is not in PATH"
      },
      {
        "type": "duplicated",
        "details": "found more than once in PATH, the first one is used",
        "paths": [
          "/home/user/go/bin/tool1",
          "/usr/local/bin/tool1"
        ]
      },
      {
        "type": "vulnerable",
        "details": "1 known vulnerability",
        "command": "gobin upgrade tool1",
        "vulnerabilities": [
          {
            "id": "GO-2025-3770",
            "url": "https://pkg.go.dev/vuln/GO-2025-3770"
          }
        ]
      }
    ]
  },
  {
    "name": "tool2",
    "issues": []
  }
]
`,
		},
		"success-fix": {
			fix:                  true,
			callListBrokenLinks:  true,
			mockListBrokenLinks:  []string{filepath.Join(goBinPath, "broken")},
			callGetSymlinkTarget: true,
			mockDiagnostics: map[string]model.BinaryDiagnostic{
				"tool1": allIssues,
				"tool2": {Name: "tool2", IsNotManaged: true, GoVersion: oldGo.GoVersion, IsRebuildable: true},
				"tool3": {Name: "tool3", IsNotManaged: true, IsOrphaned: true},
				"tool4": {Name: "tool4", NotBuiltWithGoModules: true},
			},
			mockFix: func(ctx context.Context, m *managermocks.BinaryManager) {
				tool1, tool2 := filepath.Join(goBinPath, "tool1"), filepath.Join(goBinPath, "tool2")
				tool3 := filepath.Join(goBinPath, "tool3")
				m.EXPECT().UninstallBinary(model.NewBinaryFromString("broken")).Return(model.Binary{}, nil).Once()
				m.EXPECT().UpgradeBinary(ctx, tool1, false, onProgress).Return(upgrade, nil).Once()
				m.EXPECT().DiagnoseBinary(ctx, tool1).Return(upgraded, nil).Once()
				m.EXPECT().RebuildBinary(ctx, tool2, onProgress).Return(model.Binary{}, nil).Once()
				m.EXPECT().DiagnoseBinary(ctx, tool2).Return(model.BinaryDiagnostic{Name: "tool2"}, nil).Once()
				m.EXPECT().MigrateBinary(tool3, false).Return(model.Binary{}, nil).Once()
				m.EXPECT().DiagnoseBinary(ctx, tool3).
					Return(model.BinaryDiagnostic{Name: "tool3", IsOrphaned: true}, nil).
					Once()
			},
			expectedStdOut: `✓ broken  broken link removed
✓ tool1   v1.0.0 → v1.1.0
✓ tool2   rebuilt
✓ tool3   migrated
4 changed

✗ tool1  v1.1.0
    vulnerable   1 known vulnerability
                 GO-2025-3770
✗ tool3
    local build  likely built from local source code
✗ tool4
    no modules   built without Go modules (GO111MODULE=off)

5 binaries checked, 3 with issues
`,
		},
		"success-fix-json": {
			fix:                 true,
			asJSON:              true,
			callListBrokenLinks: true,
			mockDiagnostics: map[string]model.BinaryDiagnostic{
				"tool1": {Name: "tool1", IsNotManaged: true},
				"tool2": {Name: "tool2"},
			},
			mockFix: func(ctx context.Context, m *managermocks.BinaryManager) {
				tool1 := filepath.Join(goBinPath, "tool1")
				m.EXPECT().MigrateBinary(tool1, false).Return(model.Binary{}, nil).Once()
				m.EXPECT().DiagnoseBinary(ctx, tool1).Return(model.BinaryDiagnostic{Name: "tool1"}, nil).Once()
			},
			expectedStdOut: `[
  {
    "name": "tool1",
    "issues": [],
    "applied": "gobin migrate tool1"
  },
  {
    "name": "tool2",
    "issues": []
  }
]
`,
		},
		"success-fix-nothing": {
			fix:                 true,
			callListBrokenLinks: true,
			mockDiagnostics:     map[string]model.BinaryDiagnostic{"tool1": {Name: "tool1"}},
			expectedStdOut:      "1 binaries checked, 0 with issues\n",
		},
		"error-fix": {
			fix:                 true,
			callListBrokenLinks: true,
			mockDiagnostics: map[string]model.BinaryDiagnostic{
				"tool1": {Name: "tool1", IsNotManaged: true},
				"tool2": {Name: "tool2", IsNotManaged: true},
			},
			mockFix: func(ctx context.Context, m *managermocks.BinaryManager) {
				tool1, tool2 := filepath.Join(goBinPath, "tool1"), filepath.Join(goBinPath, "tool2")
				m.EXPECT().MigrateBinary(tool1, false).Return(model.Binary{}, errUnexpected).Once()
				m.EXPECT().MigrateBinary(tool2, false).Return(model.Binary{}, nil).Once()
				m.EXPECT().DiagnoseBinary(ctx, tool2).Return(model.BinaryDiagnostic{}, errUnexpected).Once()
			},
			expectedErr: "error fixing binary \"tool1\": unexpected error\n" +
				"error diagnosing binary \"tool2\": unexpected error",
			expectedStdOut: `0 changed, 2 failed

✗ tool1
    not managed  gobin cannot switch its versions  gobin migrate tool1
✗ tool2
    not managed  gobin cannot switch its versions  gobin migrate tool2

2 binaries checked, 2 with issues
`,
		},
		"error-json-failed-check": {
			asJSON:              true,
			callListBrokenLinks: true,
			mockDiagnostics: map[string]model.BinaryDiagnostic{
				"tool1": {Name: "tool1", FailedChecks: []error{errUnexpected}},
			},
			expectedErr: "some checks could not be done",
			expectedStdOut: `[
  {
    "name": "tool1",
    "issues": [],
    "failedChecks": [
      "unexpected error"
    ]
  }
]
`,
		},
		"error-diagnose-binary": {
			callListBrokenLinks: true,
			mockDiagnostics:     map[string]model.BinaryDiagnostic{"tool1": {Name: "tool1"}},
			mockDiagnoseErrs:    map[string]error{"tool2": errUnexpected},
			expectedErr:         `error diagnosing binary "tool2": unexpected error`,
			expectedStdOut:      "1 binaries checked, 0 with issues\n",
		},
		"error-failed-check": {
			callListBrokenLinks: true,
			mockDiagnostics: map[string]model.BinaryDiagnostic{
				"tool1": {Name: "tool1", FailedChecks: []error{errUnexpected}},
			},
			expectedErr: "some checks could not be done",
			expectedStdOut: `? tool1
    not checked  unexpected error

1 binaries checked, 0 with issues, 1 not fully checked
`,
		},
		"error-list-binaries": {
			mockListBinariesErr: errUnexpected,
			expectedErr:         "unexpected error",
		},
		"error-list-broken-links": {
			callListBrokenLinks:    true,
			mockListBrokenLinksErr: errUnexpected,
			expectedErr:            "unexpected error",
		},
		"error-get-symlink-target": {
			callListBrokenLinks:     true,
			mockListBrokenLinks:     []string{filepath.Join(goBinPath, "broken")},
			callGetSymlinkTarget:    true,
			mockGetSymlinkTargetErr: errUnexpected,
			expectedErr:             "unexpected error",
		},
		"error-write": {
			callListBrokenLinks: true,
			writeErr:            true,
			expectedErr:         "unexpected error",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			fs := systemmocks.NewFileSystem(t)
			binaryManager := managermocks.NewBinaryManager(t)

			// If the links cannot be read, no binary is diagnosed.
			var binPaths []string
			for bin, diag := range tc.mockDiagnostics {
				path := filepath.Join(goBinPath, bin)
				binPaths = append(binPaths, path)
				binaryManager.EXPECT().DiagnoseBinary(t.Context(), path).Return(diag, nil).Once()
			}
			for bin, diagErr := range tc.mockDiagnoseErrs {
				path := filepath.Join(goBinPath, bin)
				binPaths = append(binPaths, path)
				binaryManager.EXPECT().DiagnoseBinary(t.Context(), path).
					Return(model.BinaryDiagnostic{}, diagErr).
					Once()
			}

			fs.EXPECT().ListBinaries(goBinPath).Return(binPaths, tc.mockListBinariesErr).Once()
			if tc.callListBrokenLinks {
				fs.EXPECT().ListBrokenLinks(goBinPath).
					Return(tc.mockListBrokenLinks, tc.mockListBrokenLinksErr).
					Once()
			}
			if tc.callGetSymlinkTarget {
				fs.EXPECT().SymlinkTarget(tc.mockListBrokenLinks[0]).
					Return("/target", tc.mockGetSymlinkTargetErr).
					Once()
			}

			// The results are printed in the order in which they finish.
			parallelism := 2
			if tc.mockFix != nil {
				parallelism = 1
				tc.mockFix(t.Context(), binaryManager)
			}

			var stdOut bytes.Buffer
			gobin := gobin.NewGobin(binaryManager, fs, nil, writer(&stdOut, tc.writeErr), false, false, workspace)
			assertError(t, tc.expectedErr, gobin.DiagnoseBinaries(t.Context(), tc.fix, tc.asJSON, parallelism))
			assert.Equal(t, tc.expectedStdOut, stdOut.String())
		})
	}
}

func TestGobin_ExportBinaries(t *testing.T) {
	t.Parallel()

	released := newBinaryInfo("tool", "example.com/org/tool", "v1.0.0")
	released.PackagePath, released.ModuleSum = "example.com/org/tool", "h1:sum"
	released.Tags = model.Tags{"sqlite", "json"}
	commit := newBinaryInfo("commit", "example.com/commit", "v1.0.1-0.20261230174559-af6aedc722f0")
	commit.PackagePath = "example.com/commit"

	local := newBinaryInfo("local", "example.com/local", "(devel)")
	const warnings = "- local  built from local source code, skipped\n"

	cases := map[string]struct {
		asJSON           bool
		mockInfosErr     error
		writeErr         bool
		expectedErr      string
		expectedStdOut   string
		expectedWarnings string
	}{
		"success": {
			expectedStdOut: "example.com/commit@v1.0.1-0.20261230174559-af6aedc722f0\n" +
				"example.com/org/tool@v1.0.0 --tags sqlite,json\n",
			expectedWarnings: warnings,
		},
		"success-json": {
			asJSON: true,
			expectedStdOut: `[
  {
    "package": "example.com/commit",
    "version": "v1.0.1-0.20261230174559-af6aedc722f0",
    "kind": "latest"
  },
  {
    "package": "example.com/org/tool",
    "version": "v1.0.0",
    "kind": "latest",
    "tags": [
      "sqlite",
      "json"
    ]
  }
]
`,
			expectedWarnings: warnings,
		},
		"error-list-binaries": {mockInfosErr: errUnexpected, expectedErr: "unexpected error"},
		"error-write": {
			writeErr: true, expectedErr: "unexpected error", expectedWarnings: warnings,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			binaryManager := managermocks.NewBinaryManager(t)
			binaryManager.EXPECT().AllBinaryInfos(false).
				Return([]model.BinaryInfo{released, local, commit}, tc.mockInfosErr).
				Once()
			if tc.mockInfosErr == nil {
				binaryManager.EXPECT().CheckDownloadable(t.Context(), released).Return(nil).Once()
				binaryManager.EXPECT().CheckDownloadable(t.Context(), local).Return(manager.ErrLocalBuild).Once()
				binaryManager.EXPECT().CheckDownloadable(t.Context(), commit).Return(nil).Once()
			}

			var stdOut, stdErr bytes.Buffer
			gobin := gobin.NewGobin(binaryManager, nil, nil, writer(&stdOut, tc.writeErr), false, false, nil)
			assertError(t, tc.expectedErr, gobin.ExportBinaries(t.Context(), tc.asJSON, &stdErr))
			assert.Equal(t, tc.expectedStdOut, stdOut.String())
			assert.Equal(t, tc.expectedWarnings, stdErr.String())
		})
	}
}

func TestGobin_ImportBinaries(t *testing.T) {
	t.Parallel()

	const pkg = "example.com/org/tool"

	installed := newBinaryInfo("tool", pkg, "v1.0.0")
	installed.PackagePath = pkg

	cases := map[string]struct {
		file            string
		callInfos       bool
		mockInfosErr    error
		expectedInstall *model.ExportedBinary
		mockInstallErr  error
		expectedErr     string
		expectedStdOut  string
	}{
		"success-skip-installed": {
			file:      "# Tools\n\n" + pkg + "@v1.0.0 # keep\n" + pkg + "@v1.0.0 --name other --kind major\n",
			callInfos: true,
			expectedInstall: &model.ExportedBinary{
				Package: model.NewPackage(pkg + "@v1.0.0"),
				Name:    "other",
				Kind:    model.KindMajor,
			},
			expectedStdOut: "✓ other-v1  v1.0.0\n1 installed, 1 already installed\n",
		},
		"success-replace-version": {
			file:            pkg + "@v1.1.0",
			callInfos:       true,
			expectedInstall: &model.ExportedBinary{Package: model.NewPackage(pkg + "@v1.1.0"), Kind: model.KindLatest},
			expectedStdOut:  "✓ tool  v1.1.0\n1 installed\n",
		},
		"success-replace-tags": {
			file:      pkg + "@v1.0.0 --tags json",
			callInfos: true,
			expectedInstall: &model.ExportedBinary{
				Package: model.NewPackage(pkg + "@v1.0.0"),
				Kind:    model.KindLatest,
				Tags:    model.Tags{"json"},
			},
			expectedStdOut: "✓ tool  v1.0.0\n1 installed\n",
		},
		"success-link-not-known-yet": {
			file:      pkg + "@v1.0.0\n" + pkg + " --kind major\n",
			callInfos: true,
			expectedInstall: &model.ExportedBinary{
				Package: model.NewPackage(pkg),
				Kind:    model.KindMajor,
			},
			expectedStdOut: "✓ tool  latest\n1 installed, 1 already installed\n",
		},
		"error-install": {
			file:            pkg + "@v1.1.0",
			callInfos:       true,
			expectedInstall: &model.ExportedBinary{Package: model.NewPackage(pkg + "@v1.1.0"), Kind: model.KindLatest},
			mockInstallErr:  errUnexpected,
			expectedErr:     `error installing package "example.com/org/tool@v1.1.0": unexpected error`,
			expectedStdOut:  "0 installed, 1 failed\n",
		},
		"success-utf-16": {
			file:           "\xff\xfe" + strings.Join(strings.Split(pkg+"@v1.0.0\r\n", ""), "\x00") + "\x00",
			callInfos:      true,
			expectedStdOut: "0 installed, 1 already installed\n",
		},
		"success-utf-8-with-mark": {
			file:           "\xef\xbb\xbf" + pkg + "@v1.0.0\r\n",
			callInfos:      true,
			expectedStdOut: "0 installed, 1 already installed\n",
		},
		"error-invalid-line": {
			file:        pkg + "\n" + pkg + " --kind patch\n",
			expectedErr: `line 2: invalid value "patch" for flag -kind: invalid kind "patch", allowed values are: [latest major minor]`,
		},
		"error-same-link": {
			file:        pkg + "@v1.0.0\n\n" + pkg + "@v1.1.0\n",
			expectedErr: pkg + "@v1.0.0 and " + pkg + `@v1.1.0 would both be linked as "tool"`,
		},
		"success-json": {
			file:      `[{"package": "` + pkg + `", "version": "v1.0.0"}, {"package": "` + pkg + `", "name": "other"}]`,
			callInfos: true,
			expectedInstall: &model.ExportedBinary{
				Package: model.NewPackage(pkg),
				Name:    "other",
				Kind:    model.KindLatest,
			},
			expectedStdOut: "✓ other  latest\n1 installed, 1 already installed\n",
		},
		"error-json-unknown-field": {
			file:        `[{"package": "` + pkg + `", "path": "/go/bin/tool"}]`,
			expectedErr: `invalid JSON: json: unknown field "path"`,
		},
		"error-json-invalid-kind": {
			file:        `[{"package": "` + pkg + `", "kind": "patch"}]`,
			expectedErr: `invalid JSON: invalid kind "patch", allowed values are: [latest major minor]`,
		},
		"error-json-invalid-tag": {
			file:        `[{"package": "` + pkg + `", "tags": ["a b"]}]`,
			expectedErr: `item 1: invalid build tag "a b", only letters, numbers, _ and . are allowed`,
		},
		"error-json-missing-package": {
			file:        `[{"package": "` + pkg + `"}, {"name": "other"}]`,
			expectedErr: "item 2: invalid package: @latest",
		},
		"error-list-binaries": {
			file: pkg, callInfos: true, mockInfosErr: errUnexpected, expectedErr: "unexpected error",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			binaryManager := managermocks.NewBinaryManager(t)
			if tc.callInfos {
				binaryManager.EXPECT().AllBinaryInfos(false).
					Return([]model.BinaryInfo{installed}, tc.mockInfosErr).
					Once()
			}
			if bin := tc.expectedInstall; bin != nil {
				binaryManager.EXPECT().
					InstallPackage(t.Context(), bin.Package, bin.Name, bin.Kind, bin.Tags, mock.AnythingOfType("func(string)")).
					Return(model.NewBinary("tool", bin.Package.Version, ""), tc.mockInstallErr).
					Once()
			}

			var stdOut bytes.Buffer
			gobin := gobin.NewGobin(binaryManager, nil, nil, &stdOut, false, false, nil)
			assertError(t, tc.expectedErr, gobin.ImportBinaries(t.Context(), 1, strings.NewReader(tc.file)))
			assert.Equal(t, tc.expectedStdOut, stdOut.String())
		})
	}
}

func TestGobin_InstallPackages(t *testing.T) {
	t.Parallel()

	const (
		tool          = "example.com/org/tool"
		severalLinks  = "\n   To install several versions, give each its own link: --kind major or --kind minor"
		installFailed = `error installing package "example.com/org/tool@latest"`
	)

	cases := map[string]struct {
		kind             model.Kind
		packages         []string
		expectedInstalls []string
		mockInstallErr   error
		expectedErr      string
	}{
		"success-same-package-twice": {
			kind:             model.KindLatest,
			packages:         []string{tool, tool},
			expectedInstalls: []string{tool},
		},
		"success-versions-with-different-links": {
			kind:             model.KindMinor,
			packages:         []string{tool + "@v1.0", tool + "@v1.1"},
			expectedInstalls: []string{tool + "@v1.0", tool + "@v1.1"},
		},
		"success-versions-not-known-yet": {
			kind:             model.KindMinor,
			packages:         []string{tool, tool + "@v1", tool + "@v1.1"},
			expectedInstalls: []string{tool, tool + "@v1", tool + "@v1.1"},
		},
		"error-versions-with-same-link": {
			kind:     model.KindLatest,
			packages: []string{tool + "@v1.0.0", tool + "@v1.1.0"},
			expectedErr: tool + "@v1.0.0 and " + tool + `@v1.1.0 would both be linked as "tool"` +
				severalLinks,
		},
		"error-majors-with-same-link": {
			kind:     model.KindLatest,
			packages: []string{tool, tool + "/v2"},
			expectedErr: tool + "/v2@latest and " + tool + `@latest would both be linked as "tool"` +
				severalLinks,
		},
		"error-minors-with-same-major": {
			kind:     model.KindMajor,
			packages: []string{tool + "@v1.0", tool + "@v1.1"},
			expectedErr: tool + "@v1.0 and " + tool + `@v1.1 would both be linked as "tool-v1"` +
				severalLinks,
		},
		"error-packages-with-same-name": {
			kind:     model.KindLatest,
			packages: []string{tool, "example.com/another/tool"},
			expectedErr: "example.com/another/tool@latest and " + tool + `@latest would both be linked as "tool"` +
				"\n   Install one of them separately with another name: --name <name>",
		},
		"error-install-package": {
			packages:         []string{tool},
			expectedInstalls: []string{tool},
			mockInstallErr:   errUnexpected,
			expectedErr:      installFailed + ": unexpected error",
		},
		"error-go-command": {
			packages:         []string{tool},
			expectedInstalls: []string{tool},
			mockInstallErr:   errors.New("exit status 1\ngo: module not found"),
			expectedErr:      installFailed + ": exit status 1\ngo: module not found",
		},
		"error-name-taken": {
			packages:         []string{tool},
			expectedInstalls: []string{tool},
			mockInstallErr:   &manager.NameTakenError{Name: "tool", Package: "example.com/other/tool"},
			expectedErr: installFailed + `: name "tool" is already used by example.com/other/tool` +
				"\n   To use another name: gobin install example.com/org/tool@latest --name <name>" +
				"\n   To replace it: gobin uninstall tool, then gobin prune tool",
		},
		"error-name-taken-by-file": {
			packages:         []string{tool},
			expectedInstalls: []string{tool},
			mockInstallErr:   &manager.NameTakenError{Name: "tool"},
			expectedErr: installFailed + `: name "tool" is already used by a file that is not a Go binary` +
				"\n   To use another name: gobin install example.com/org/tool@latest --name <name>",
		},
		"error-link-conflict": {
			packages:         []string{tool},
			expectedInstalls: []string{tool},
			mockInstallErr:   &manager.LinkConflictError{Link: "tool-v1"},
			expectedErr:      installFailed + `: more than one version would be linked as "tool-v1"` + severalLinks,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			binaryManager := managermocks.NewBinaryManager(t)
			for _, pkg := range tc.expectedInstalls {
				binaryManager.EXPECT().
					InstallPackage(t.Context(), model.NewPackage(pkg), "", tc.kind, model.Tags{"json"}, mock.AnythingOfType("func(string)")).
					Return(model.NewBinaryFromString("tool@v1.0.0"), tc.mockInstallErr).
					Once()
			}

			packages := make([]model.Package, len(tc.packages))
			for i, pkg := range tc.packages {
				packages[i] = model.NewPackage(pkg)
			}

			gobin := gobin.NewGobin(binaryManager, nil, nil, io.Discard, false, false, nil)
			assertError(
				t,
				tc.expectedErr,
				gobin.InstallPackages(t.Context(), 2, "", tc.kind, model.Tags{"json"}, packages...),
			)
		})
	}
}

func TestGobin_ListBinaries(t *testing.T) {
	t.Parallel()

	unmanaged := newBinaryInfo("tool1", "example.com/org/tool", "v0.1.0")
	managed := newBinaryInfo("tool2", "example.com/org/tool/v2", "v2.1.0")
	managed.IsManaged = true
	unpinned := newBinaryInfo("tool", "example.com/org/tool", "v1.1.0")
	pinned := newBinaryInfo("tool", "example.com/org/tool/v2", "v2.1.0")
	pinned.IsPinned, pinned.IsManaged = true, true
	pinned.FullPath, pinned.InstallPath = "/internal/tool@v2.1.0", "/internal/tool@v2.1.0"

	cases := map[string]struct {
		managed                  bool
		asJSON                   bool
		useColors                bool
		mockGetAllBinaryInfos    []model.BinaryInfo
		mockGetAllBinaryInfosErr error
		writeErr                 bool
		expectedErr              string
		expectedStdOut           string
	}{
		"success-installed": {
			useColors:             true,
			mockGetAllBinaryInfos: []model.BinaryInfo{managed, unmanaged},
			expectedStdOut: "NAME   VERSION  MODULE\n" +
				"tool1  v0.1.0   example.com/org/tool     \033[90mnot managed\033[0m\n" +
				"tool2  v2.1.0   example.com/org/tool/v2\n",
		},
		"success-managed": {
			managed:               true,
			useColors:             true,
			mockGetAllBinaryInfos: []model.BinaryInfo{unpinned, pinned},
			expectedStdOut: "NAME  VERSION  MODULE\n" +
				"tool  v2.1.0   example.com/org/tool/v2  \033[32mpinned\033[0m\n" +
				"tool  v1.1.0   example.com/org/tool\n",
		},
		"success-without-colors": {
			mockGetAllBinaryInfos: []model.BinaryInfo{unmanaged},
			expectedStdOut: "NAME   VERSION  MODULE\n" +
				"tool1  v0.1.0   example.com/org/tool  not managed\n",
		},
		"success-none-installed": {expectedStdOut: "No binaries installed\n"},
		"success-none-managed":   {managed: true, expectedStdOut: "No managed binaries\n"},
		"success-json-managed": {
			managed:               true,
			asJSON:                true,
			mockGetAllBinaryInfos: []model.BinaryInfo{pinned},
			expectedStdOut: `[
  {
    "name": "tool",
    "path": "/internal/tool@v2.1.0",
    "installPath": "/internal/tool@v2.1.0",
    "managed": true,
    "pinned": true,
    "package": "",
    "module": {
      "path": "example.com/org/tool/v2",
      "version": "v2.1.0"
    },
    "goVersion": "",
    "os": "",
    "arch": ""
  }
]
`,
		},
		"success-json-none": {
			asJSON:                true,
			mockGetAllBinaryInfos: []model.BinaryInfo{},
			expectedStdOut:        "[]\n",
		},
		"error-get-all-binary-infos": {
			mockGetAllBinaryInfosErr: errUnexpected,
			expectedErr:              "unexpected error",
		},
		"error-write": {
			writeErr:    true,
			expectedErr: "unexpected error",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			binaryManager := managermocks.NewBinaryManager(t)
			binaryManager.EXPECT().AllBinaryInfos(tc.managed).
				Return(tc.mockGetAllBinaryInfos, tc.mockGetAllBinaryInfosErr).
				Once()

			var stdOut bytes.Buffer
			gobin := gobin.NewGobin(
				binaryManager, nil, nil, writer(&stdOut, tc.writeErr), false, tc.useColors, nil,
			)
			assertError(t, tc.expectedErr, gobin.ListBinaries(tc.managed, tc.asJSON))
			assert.Equal(t, tc.expectedStdOut, stdOut.String())
		})
	}
}

func TestGobin_ListOutdatedBinaries(t *testing.T) {
	t.Parallel()

	const table = "NAME   CURRENT  LATEST  MODULE\n" +
		"tool1  \033[31mv0.1.0\033[0m   \033[32mv0.2.0\033[0m  example.com/org/tool1\n\n" +
		"1 of 2 binaries outdated. To upgrade them: gobin upgrade --all --major\n"

	outdated := model.BinaryUpgradeInfo{
		BinaryInfo:         newBinaryInfo("tool1", "example.com/org/tool1", "v0.1.0"),
		LatestModule:       model.NewModule("example.com/org/tool1", model.NewVersion("v0.2.0")),
		IsUpgradeAvailable: true,
	}
	upToDate := model.BinaryUpgradeInfo{
		BinaryInfo:   newBinaryInfo("tool2", "example.com/org/tool2", "v1.1.0"),
		LatestModule: model.NewModule("example.com/org/tool2", model.NewVersion("v1.1.0")),
	}
	alsoOutdated := model.BinaryUpgradeInfo{
		BinaryInfo:         newBinaryInfo("tool4", "example.com/org/tool4", "v1.0.0"),
		LatestModule:       model.NewModule("example.com/org/tool4", model.NewVersion("v1.1.0")),
		IsUpgradeAvailable: true,
	}
	other := newBinaryInfo("tool3", "example.com/org/tool3", "v1.0.0")

	cases := map[string]struct {
		asJSON                   bool
		mockGetAllBinaryInfosErr error
		mockUpgradeInfos         []model.BinaryUpgradeInfo
		callOther                bool
		mockOtherErr             error
		writeErr                 bool
		expectedErr              string
		expectedStdOut           string
	}{
		"success-outdated": {
			mockUpgradeInfos: []model.BinaryUpgradeInfo{upToDate, outdated},
			expectedStdOut:   table,
		},
		"success-outdated-sorted-by-name": {
			mockUpgradeInfos: []model.BinaryUpgradeInfo{alsoOutdated, outdated},
			expectedStdOut: "NAME   CURRENT  LATEST  MODULE\n" +
				"tool1  \033[31mv0.1.0\033[0m   \033[32mv0.2.0\033[0m  example.com/org/tool1\n" +
				"tool4  \033[31mv1.0.0\033[0m   \033[32mv1.1.0\033[0m  example.com/org/tool4\n\n" +
				"2 of 2 binaries outdated. To upgrade them: gobin upgrade --all --major\n",
		},
		"success-up-to-date": {
			mockUpgradeInfos: []model.BinaryUpgradeInfo{upToDate},
			expectedStdOut:   "\033[32m✓\033[0m All binaries are up to date\n",
		},
		"success-skip-built-without-go-modules": {
			callOther:      true,
			mockOtherErr:   toolchain.ErrBinaryBuiltWithoutGoModules,
			expectedStdOut: "\033[32m✓\033[0m All binaries are up to date\n",
		},
		"error-json-with-outdated": {
			asJSON:           true,
			mockUpgradeInfos: []model.BinaryUpgradeInfo{outdated},
			callOther:        true,
			mockOtherErr:     errUnexpected,
			expectedErr:      `error checking binary "tool3": unexpected error`,
			expectedStdOut: `[
  {
    "name": "tool1",
    "path": "/go/bin/tool1",
    "installPath": "",
    "managed": false,
    "pinned": false,
    "package": "",
    "module": {
      "path": "example.com/org/tool1",
      "version": "v0.1.0"
    },
    "goVersion": "",
    "os": "",
    "arch": "",
    "latestModule": {
      "path": "example.com/org/tool1",
      "version": "v0.2.0"
    }
  }
]
`,
		},
		"success-json-up-to-date": {
			asJSON:           true,
			mockUpgradeInfos: []model.BinaryUpgradeInfo{upToDate},
			expectedStdOut:   "[]\n",
		},
		"error-with-outdated": {
			mockUpgradeInfos: []model.BinaryUpgradeInfo{outdated},
			callOther:        true,
			mockOtherErr:     errUnexpected,
			expectedErr:      `error checking binary "tool3": unexpected error`,
			expectedStdOut:   table,
		},
		"error-without-outdated": {
			mockUpgradeInfos: []model.BinaryUpgradeInfo{upToDate},
			callOther:        true,
			mockOtherErr:     errUnexpected,
			expectedErr:      `error checking binary "tool3": unexpected error`,
		},
		"error-get-all-binary-infos": {
			mockGetAllBinaryInfosErr: errUnexpected,
			expectedErr:              "unexpected error",
		},
		"error-write": {
			mockUpgradeInfos: []model.BinaryUpgradeInfo{outdated},
			writeErr:         true,
			expectedErr:      "unexpected error",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			binaryManager := managermocks.NewBinaryManager(t)

			var infos []model.BinaryInfo
			for _, info := range tc.mockUpgradeInfos {
				infos = append(infos, info.BinaryInfo)
				binaryManager.EXPECT().BinaryUpgradeInfo(t.Context(), info.BinaryInfo, true).
					Return(info, nil).
					Once()
			}
			if tc.callOther {
				infos = append(infos, other)
				binaryManager.EXPECT().BinaryUpgradeInfo(t.Context(), other, true).
					Return(model.BinaryUpgradeInfo{}, tc.mockOtherErr).
					Once()
			}
			binaryManager.EXPECT().AllBinaryInfos(false).
				Return(infos, tc.mockGetAllBinaryInfosErr).
				Once()

			var stdOut bytes.Buffer
			gobin := gobin.NewGobin(binaryManager, nil, nil, writer(&stdOut, tc.writeErr), false, true, nil)
			assertError(t, tc.expectedErr, gobin.ListOutdatedBinaries(t.Context(), true, tc.asJSON, 1))
			assert.Equal(t, tc.expectedStdOut, stdOut.String())
		})
	}
}

func TestGobin_MigrateBinaries(t *testing.T) {
	t.Parallel()

	workspace := newWorkspace(t)
	goBinPath := workspace.GoBinPath()
	migrateErrs := map[string]error{"tool1": manager.ErrBinaryAlreadyManaged, "tool2": errUnexpected, "tool3": nil}

	cases := map[string]struct {
		bins                []model.Binary
		dryRun              bool
		callListBinaries    bool
		mockListBinariesErr error
		mockMigrateErrs     map[string]error
		expectedErr         string
		expectedStdOut      string
	}{
		"error-all-binaries": {
			callListBinaries: true,
			mockMigrateErrs:  migrateErrs,
			expectedErr:      `error migrating binary "tool2": unexpected error`,
			expectedStdOut: "- tool1  already managed\n✓ tool3  v1.0.0\n" +
				"1 migrated, 1 already managed, 1 failed\n",
		},
		"error-dry-run": {
			dryRun:           true,
			callListBinaries: true,
			mockMigrateErrs:  migrateErrs,
			expectedErr:      `error migrating binary "tool2": unexpected error`,
			expectedStdOut: "- tool1  already managed\n- tool3  v1.0.0\n" +
				"1 to migrate, 1 already managed, 1 failed\n",
		},
		"error-given-binaries": {
			bins: []model.Binary{
				model.NewBinaryFromString("tool1"),
				model.NewBinaryFromString("tool2"),
				model.NewBinaryFromString("tool3"),
			},
			mockMigrateErrs: migrateErrs,
			expectedErr:     "binary \"tool1\" already managed\nerror migrating binary \"tool2\": unexpected error",
			expectedStdOut:  "✓ tool3  v1.0.0\n1 migrated, 2 failed\n",
		},
		"error-list-binaries": {
			callListBinaries:    true,
			mockListBinariesErr: errUnexpected,
			expectedErr:         "unexpected error",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			fs := systemmocks.NewFileSystem(t)
			binaryManager := managermocks.NewBinaryManager(t)

			var binPaths []string
			for bin, migrateErr := range tc.mockMigrateErrs {
				path := filepath.Join(goBinPath, bin)
				binPaths = append(binPaths, path)
				binaryManager.EXPECT().MigrateBinary(path, tc.dryRun).
					Return(model.NewBinaryFromString(bin+"@v1.0.0"), migrateErr).
					Once()
			}
			if tc.callListBinaries {
				slices.Sort(binPaths)
				fs.EXPECT().ListBinaries(goBinPath).Return(binPaths, tc.mockListBinariesErr).Once()
			}

			var stdOut bytes.Buffer
			gobin := gobin.NewGobin(binaryManager, fs, nil, &stdOut, false, false, workspace)
			assertError(t, tc.expectedErr, gobin.MigrateBinaries(t.Context(), tc.dryRun, tc.bins...))
			assert.Equal(t, tc.expectedStdOut, stdOut.String())
		})
	}
}

func TestGobin_PinBinaries(t *testing.T) {
	t.Parallel()

	bin1, bin2 := model.NewBinaryFromString("tool1@v1"), model.NewBinaryFromString("tool2")
	bin3 := model.NewBinaryFromString("tool3@v1")
	binaryManager := managermocks.NewBinaryManager(t)
	binaryManager.EXPECT().PinBinary(bin1, model.KindMajor).Return(model.Binary{}, toolchain.ErrBinaryNotFound).Once()
	binaryManager.EXPECT().PinBinary(bin2, model.KindMajor).Return(model.Binary{}, errUnexpected).Once()
	binaryManager.EXPECT().PinBinary(bin3, model.KindMajor).
		Return(model.NewBinaryFromString("tool3@v1.2.0"), nil).
		Once()

	var stdOut bytes.Buffer
	gobin := gobin.NewGobin(binaryManager, nil, nil, &stdOut, false, false, nil)
	assertError(t, "binary \"tool1@v1\" not found\nerror pinning binary \"tool2\": unexpected error",
		gobin.PinBinaries(t.Context(), model.KindMajor, bin1, bin2, bin3))
	assert.Equal(t, "✓ tool3  v1.2.0\n1 pinned, 2 failed\n", stdOut.String())
}

func TestGobin_PrintBinaryInfo(t *testing.T) {
	t.Parallel()

	workspace := newWorkspace(t)
	path := filepath.Join(workspace.GoBinPath(), "tool")

	managed := newBinaryInfo("tool", "example.com/org/tool", "v0.1.0")
	managed.FullPath = path
	managed.IsManaged, managed.IsPinned = true, true
	managed.PinnedVersion = model.NewLatestVersion()
	managed.InstallPath = "/internal/tool@v0.1.0"
	managed.PackagePath = "example.com/org/tool/cmd/tool"
	managed.ModuleSum = "h1:sum="
	managed.GoVersion = "go1.24.5"
	managed.OS, managed.Arch, managed.Feature = "darwin", "arm64", "v8.0"
	managed.Tags = model.Tags{"sqlite", "json"}
	managed.EnvVars = []string{"CGO_ENABLED=1", "GOFLAGS=-trimpath"}

	unmanaged := managed
	unmanaged.InstallPath = path
	unmanaged.IsManaged, unmanaged.IsPinned = false, false
	unmanaged.PinnedVersion = ""
	unmanaged.ModuleSum = ""
	unmanaged.Tags = nil
	unmanaged.CommitRevision, unmanaged.CommitTime = "dac745d", "2025-07-29T19:14:54Z"

	cases := map[string]struct {
		asJSON               bool
		mockGetBinaryInfo    model.BinaryInfo
		mockGetBinaryInfoErr error
		callGetFileSize      bool
		mockGetFileSizeErr   error
		expectedErr          string
		expectedStdOut       string
	}{
		"success-managed": {
			mockGetBinaryInfo: managed,
			callGetFileSize:   true,
			expectedStdOut: `tool  v0.1.0

Path        ` + path + `
Location    /internal/tool@v0.1.0
Pinned      latest
Size        8.1 MB
Package     example.com/org/tool/cmd/tool
Module      example.com/org/tool@v0.1.0
Module Sum  h1:sum=
Go Version  go1.24.5
Platform    darwin/arm64/v8.0
Build Tags  sqlite,json
Env Vars    CGO_ENABLED=1
            GOFLAGS=-trimpath
`,
		},
		"success-unmanaged": {
			mockGetBinaryInfo: unmanaged,
			callGetFileSize:   true,
			expectedStdOut: `tool  v0.1.0

Path        ` + path + `
Location    not managed
Pinned      no
Size        8.1 MB
Package     example.com/org/tool/cmd/tool
Module      example.com/org/tool@v0.1.0
Module Sum  none
Commit      dac745d (2025-07-29T19:14:54Z)
Go Version  go1.24.5
Platform    darwin/arm64/v8.0
Env Vars    CGO_ENABLED=1
            GOFLAGS=-trimpath
`,
		},
		"success-json": {
			asJSON:            true,
			mockGetBinaryInfo: managed,
			callGetFileSize:   true,
			expectedStdOut: `{
  "name": "tool",
  "path": ` + strconv.Quote(path) + `,
  "installPath": "/internal/tool@v0.1.0",
  "managed": true,
  "pinned": true,
  "pinnedVersion": "latest",
  "size": 8123456,
  "package": "example.com/org/tool/cmd/tool",
  "module": {
    "path": "example.com/org/tool",
    "version": "v0.1.0"
  },
  "moduleSum": "h1:sum=",
  "goVersion": "go1.24.5",
  "os": "darwin",
  "arch": "arm64",
  "feature": "v8.0",
  "tags": [
    "sqlite",
    "json"
  ],
  "envVars": [
    "CGO_ENABLED=1",
    "GOFLAGS=-trimpath"
  ]
}
`,
		},
		"error-get-file-size": {
			mockGetBinaryInfo:  managed,
			callGetFileSize:    true,
			mockGetFileSizeErr: errUnexpected,
			expectedErr:        `error getting info for binary "tool": unexpected error`,
		},
		"error-get-binary-info": {
			mockGetBinaryInfoErr: errUnexpected,
			expectedErr:          `error getting info for binary "tool": unexpected error`,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			binaryManager := managermocks.NewBinaryManager(t)
			binaryManager.EXPECT().BinaryInfo(path).
				Return(tc.mockGetBinaryInfo, tc.mockGetBinaryInfoErr).
				Once()

			fs := systemmocks.NewFileSystem(t)
			if tc.callGetFileSize {
				fs.EXPECT().FileSize(path).Return(8_123_456, tc.mockGetFileSizeErr).Once()
			}

			var stdOut bytes.Buffer
			gobin := gobin.NewGobin(binaryManager, fs, nil, &stdOut, false, false, workspace)
			assertError(t, tc.expectedErr, gobin.PrintBinaryInfo(model.NewBinaryFromString("tool"), tc.asJSON))
			assert.Equal(t, tc.expectedStdOut, stdOut.String())
		})
	}
}

func TestGobin_PrintVersion(t *testing.T) {
	t.Parallel()

	info := newBinaryInfo("gobin", "example.com/org/gobin", "v1.0.0")
	info.GoVersion, info.OS, info.Arch = "go1.24.5", "linux", "amd64"

	cases := map[string]struct {
		short                bool
		mockGetBinaryInfoErr error
		expectedErr          string
		expectedStdOut       string
	}{
		"success":       {expectedStdOut: "v1.0.0 (go1.24.5 linux/amd64)\n"},
		"success-short": {short: true, expectedStdOut: "v1.0.0\n"},
		"error":         {mockGetBinaryInfoErr: errUnexpected, expectedErr: "unexpected error"},
		"error-short":   {short: true, mockGetBinaryInfoErr: errUnexpected, expectedErr: "unexpected error"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			binaryManager := managermocks.NewBinaryManager(t)
			binaryManager.EXPECT().BinaryInfo("/bin/gobin").Return(info, tc.mockGetBinaryInfoErr).Once()

			var stdOut bytes.Buffer
			gobin := gobin.NewGobin(binaryManager, nil, nil, &stdOut, false, false, nil)
			printVersion := gobin.PrintVersion
			if tc.short {
				printVersion = gobin.PrintShortVersion
			}

			assertError(t, tc.expectedErr, printVersion("/bin/gobin"))
			assert.Equal(t, tc.expectedStdOut, stdOut.String())
		})
	}
}

func TestGobin_PruneBinaries(t *testing.T) {
	t.Parallel()

	workspace := newWorkspace(t)
	managedPath := func(name string) string { return filepath.Join(workspace.InternalBinPath(), name) }

	const (
		question = "These binaries will be deleted:\n" +
			"  tool1  v1.0.0    3.4 MB\n  tool1  v2.0.0    3.4 MB\n  tool2  v1.1.0    3.4 MB\n" +
			"\nDelete 3 binaries (10.2 MB)? [y/N] "
		results = "✓ tool1  v1.0.0\n✓ tool1  v2.0.0\n✓ tool2  v1.1.0\n3 pruned, 10.2 MB freed\n"
	)

	allPaths := []string{managedPath("tool1@v1.0.0"), managedPath("tool1@v2.0.0"), managedPath("tool2@v1.1.0")}
	allPrunable := map[string][]string{"tool1": allPaths[:2], "tool2": allPaths[2:]}
	allPruned := map[string]error{"tool1@v1.0.0": nil, "tool1@v2.0.0": nil, "tool2@v1.1.0": nil}

	cases := map[string]struct {
		stdIn               io.Reader
		dryRun              bool
		canceled            bool
		bins                []string
		callListBinaries    bool
		mockListBinariesErr error
		mockPrunable        map[string][]string
		mockGetPrunableErr  error
		// mockFileSizePaths has a path twice if its size is read to ask, and to delete.
		mockFileSizePaths  []string
		mockGetFileSizeErr error
		mockPruneErrs      map[string]error
		expectedErr        string
		expectedStdOut     string
	}{
		"success-all-confirmed": {
			stdIn:             strings.NewReader("Yes\n"),
			callListBinaries:  true,
			mockPrunable:      allPrunable,
			mockFileSizePaths: slices.Concat(allPaths, allPaths),
			mockPruneErrs:     allPruned,
			expectedStdOut:    question + results,
		},
		"success-all-rejected": {
			stdIn:             strings.NewReader("\n"),
			callListBinaries:  true,
			mockPrunable:      allPrunable,
			mockFileSizePaths: allPaths,
			expectedStdOut:    question + "Nothing deleted\n",
		},
		"success-all-one-confirmed": {
			stdIn:             strings.NewReader("y\n"),
			callListBinaries:  true,
			mockPrunable:      map[string][]string{"tool1": nil, "tool2": allPaths[2:]},
			mockFileSizePaths: slices.Concat(allPaths[2:], allPaths[2:]),
			mockPruneErrs:     map[string]error{"tool2@v1.1.0": nil},
			expectedStdOut: "These binaries will be deleted:\n  tool2  v1.1.0    3.4 MB\n" +
				"\nDelete 1 binary (3.4 MB)? [y/N] ✓ tool2  v1.1.0\n1 pruned, 3.4 MB freed\n",
		},
		"success-all-without-asking": {
			callListBinaries:  true,
			mockPrunable:      allPrunable,
			mockFileSizePaths: allPaths,
			mockPruneErrs:     allPruned,
			expectedStdOut:    results,
		},
		"success-dry-run": {
			dryRun:            true,
			callListBinaries:  true,
			mockPrunable:      allPrunable,
			mockFileSizePaths: allPaths,
			expectedStdOut: "- tool1  v1.0.0  3.4 MB\n- tool1  v2.0.0  3.4 MB\n- tool2  v1.1.0  3.4 MB\n" +
				"3 to prune, 10.2 MB to free\n",
		},
		"success-all-pinned": {
			stdIn:            strings.NewReader(""),
			callListBinaries: true,
			mockPrunable:     map[string][]string{"tool1": nil, "tool2": nil},
			expectedStdOut:   "Nothing to prune\n",
		},
		"success-same-binary-twice": {
			bins:              []string{"tool2", "tool2@v1"},
			mockPrunable:      map[string][]string{"tool2": allPaths[2:], "tool2@v1": allPaths[2:]},
			mockFileSizePaths: allPaths[2:],
			mockPruneErrs:     map[string]error{"tool2@v1.1.0": nil},
			expectedStdOut:    "✓ tool2  v1.1.0\n1 pruned, 3.4 MB freed\n",
		},
		"error-canceled": {
			stdIn:             blockingReader{},
			canceled:          true,
			callListBinaries:  true,
			mockPrunable:      allPrunable,
			mockFileSizePaths: allPaths,
			expectedErr:       "context canceled",
			expectedStdOut:    question,
		},
		"error-list-binaries": {
			callListBinaries:    true,
			mockListBinariesErr: errUnexpected,
			expectedErr:         "unexpected error",
		},
		"error-get-prunable-paths": {
			bins:               []string{"tool1"},
			mockPrunable:       map[string][]string{"tool1": nil},
			mockGetPrunableErr: errUnexpected,
			expectedErr:        "unexpected error",
		},
		"error-get-file-size": {
			stdIn:              strings.NewReader("y\n"),
			callListBinaries:   true,
			mockPrunable:       allPrunable,
			mockFileSizePaths:  allPaths[:1],
			mockGetFileSizeErr: errUnexpected,
			expectedErr:        "unexpected error",
		},
		"error-not-found": {
			bins:               []string{"tool1"},
			mockPrunable:       map[string][]string{"tool1": nil},
			mockFileSizePaths:  []string{managedPath("tool1")},
			mockGetPrunableErr: toolchain.ErrBinaryNotFound,
			mockGetFileSizeErr: os.ErrNotExist,
			expectedErr:        `binary "tool1" not found`,
			expectedStdOut:     "0 pruned, 1 failed\n",
		},
		"error-prune-binary": {
			bins:              []string{"tool1"},
			mockPrunable:      map[string][]string{"tool1": allPaths[:2]},
			mockFileSizePaths: allPaths[:2],
			mockPruneErrs:     map[string]error{"tool1@v1.0.0": errUnexpected, "tool1@v2.0.0": nil},
			expectedErr:       `error pruning binary "tool1@v1.0.0": unexpected error`,
			expectedStdOut:    "✓ tool1  v2.0.0\n1 pruned, 1 failed, 3.4 MB freed\n",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.canceled {
				cancel()
			}

			fs := systemmocks.NewFileSystem(t)
			binaryManager := managermocks.NewBinaryManager(t)

			if tc.callListBinaries {
				fs.EXPECT().ListBinaries(workspace.InternalBinPath()).Return(allPaths, tc.mockListBinariesErr).Once()
			}
			for _, path := range tc.mockFileSizePaths {
				fs.EXPECT().FileSize(path).Return(3_400_000, tc.mockGetFileSizeErr).Once()
			}
			for bin, paths := range tc.mockPrunable {
				binaryManager.EXPECT().PrunablePaths(model.NewBinaryFromString(bin)).
					Return(paths, tc.mockGetPrunableErr).
					Once()
			}
			for bin, pruneErr := range tc.mockPruneErrs {
				binaryManager.EXPECT().PruneBinary(managedPath(bin)).Return(pruneErr).Once()
			}

			var bins []model.Binary
			for _, bin := range tc.bins {
				bins = append(bins, model.NewBinaryFromString(bin))
			}

			var stdOut bytes.Buffer
			gobin := gobin.NewGobin(binaryManager, fs, nil, &stdOut, false, false, workspace)
			assertError(t, tc.expectedErr, gobin.PruneBinaries(ctx, tc.stdIn, tc.dryRun, bins...))
			assert.Equal(t, tc.expectedStdOut, stdOut.String())
		})
	}
}

func TestGobin_RebuildBinaries(t *testing.T) {
	t.Parallel()

	workspace := newWorkspace(t)
	path := filepath.Join(workspace.GoBinPath(), "tool")

	cases := map[string]struct {
		isTerminal          bool
		mockListBinariesErr error
		callRebuildBinary   bool
		mockRebuildErr      error
		expectedErr         string
		expectedStdOut      string
	}{
		"success": {
			callRebuildBinary: true,
			expectedStdOut:    "✓ tool  v1.0.0\n1 rebuilt\n",
		},
		"success-in-terminal": {
			isTerminal:        true,
			callRebuildBinary: true,
		},
		"success-skip-local-build": {
			callRebuildBinary: true,
			mockRebuildErr:    manager.ErrLocalBuild,
			expectedStdOut:    "- tool  built from local source code, skipped\n0 rebuilt, 1 skipped\n",
		},
		"success-skip-unavailable-commit": {
			callRebuildBinary: true,
			mockRebuildErr:    manager.ErrCommitNotAvailable,
			expectedStdOut: "- tool  commit not pushed, or no network to check it, skipped\n" +
				"0 rebuilt, 1 skipped\n",
		},
		"error-list-binaries": {
			mockListBinariesErr: errUnexpected,
			expectedErr:         "unexpected error",
		},
		"error-rebuild-binary": {
			callRebuildBinary: true,
			mockRebuildErr:    errUnexpected,
			expectedErr:       `error rebuilding binary "tool": unexpected error`,
			expectedStdOut:    "0 rebuilt, 1 failed\n",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var stdOut syncBuffer
			fs := systemmocks.NewFileSystem(t)
			binaryManager := managermocks.NewBinaryManager(t)

			fs.EXPECT().ListBinaries(workspace.GoBinPath()).
				Return([]string{path}, tc.mockListBinariesErr).
				Once()
			if tc.callRebuildBinary {
				binaryManager.EXPECT().RebuildBinary(t.Context(), path, mock.AnythingOfType("func(string)")).
					Run(func(_ context.Context, _ string, onProgress func(string)) {
						onProgress("installing")
						if tc.isTerminal {
							assert.Eventually(t, func() bool {
								return strings.Contains(ansi.Strip(stdOut.String()), "tool  installing")
							}, 5*time.Second, time.Millisecond)
						}
					}).
					Return(model.NewBinaryFromString("tool@v1.0.0"), tc.mockRebuildErr).
					Once()
			}

			gobin := gobin.NewGobin(binaryManager, fs, nil, &stdOut, tc.isTerminal, false, workspace)
			assertError(t, tc.expectedErr, gobin.RebuildBinaries(t.Context(), 2))
			if tc.isTerminal {
				// The live line is removed before the summary, and the cursor is shown again.
				_, end, _ := strings.Cut(stdOut.String(), ansi.ShowCursor)
				assert.Contains(t, stdOut.String(), "✓ tool  v1.0.0")
				assert.Equal(t, "1 rebuilt\n", ansi.Strip(end))
				return
			}

			assert.Equal(t, tc.expectedStdOut, stdOut.String())
		})
	}
}

func TestGobin_ShowBinaryRepository(t *testing.T) {
	t.Parallel()

	const url = "https://example.com/org/tool"

	cases := map[string]struct {
		mockGetBinaryRepositoryErr error
		callOpen                   bool
		mockOpenErr                error
		expectedErr                string
		expectedStdOut             string
	}{
		"success-print": {
			expectedStdOut: url + "\n",
		},
		"success-open": {
			callOpen: true,
		},
		"error-get-binary-repository": {
			mockGetBinaryRepositoryErr: errUnexpected,
			expectedErr:                `error getting repository for binary "tool": unexpected error`,
		},
		"error-open": {
			callOpen:    true,
			mockOpenErr: errUnexpected,
			expectedErr: "error opening " + url + ": unexpected error",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			bin := model.NewBinaryFromString("tool")
			resource := systemmocks.NewResource(t)
			binaryManager := managermocks.NewBinaryManager(t)

			binaryManager.EXPECT().BinaryRepository(t.Context(), bin).
				Return(url, tc.mockGetBinaryRepositoryErr).
				Once()
			if tc.callOpen {
				resource.EXPECT().Open(t.Context(), url).Return(tc.mockOpenErr).Once()
			}

			var stdOut bytes.Buffer
			gobin := gobin.NewGobin(binaryManager, nil, resource, &stdOut, false, false, nil)
			assertError(t, tc.expectedErr, gobin.ShowBinaryRepository(t.Context(), bin, tc.callOpen))
			assert.Equal(t, tc.expectedStdOut, stdOut.String())
		})
	}
}

func TestGobin_UninstallBinaries(t *testing.T) {
	t.Parallel()

	binaryManager := managermocks.NewBinaryManager(t)
	uninstall := func(name, kept string, err error) model.Binary {
		bin := model.NewBinaryFromString(name)
		binaryManager.EXPECT().UninstallBinary(bin).Return(model.NewBinaryFromString(kept), err).Once()

		return bin
	}

	var stdOut bytes.Buffer
	gobin := gobin.NewGobin(binaryManager, nil, nil, &stdOut, false, false, nil)
	assertError(t, "binary \"tool1\" not found\nerror uninstalling binary \"tool2\": unexpected error",
		gobin.UninstallBinaries(t.Context(),
			uninstall("tool1", "", os.ErrNotExist),
			uninstall("tool2", "", errUnexpected),
			uninstall("tool3", "", nil),
			uninstall("tool4-v1", "tool4@v1.2.0", nil),
		))
	assert.Equal(t, `✓ tool3     file deleted
✓ tool4-v1  link removed, to delete the file: gobin prune tool4@v1.2.0
2 uninstalled, 2 failed
`, stdOut.String())
}

func TestGobin_UpgradeBinaries(t *testing.T) {
	t.Parallel()

	workspace := newWorkspace(t)
	path := filepath.Join(workspace.GoBinPath(), "tool")

	outdated := model.BinaryUpgradeInfo{
		BinaryInfo:         newBinaryInfo("tool", "example.com/org/tool", "v1.0.0"),
		LatestModule:       model.NewModule("example.com/org/tool", model.NewVersion("v1.1.0")),
		IsUpgradeAvailable: true,
	}

	cases := map[string]struct {
		dryRun              bool
		mockListBinariesErr error
		callGetBinaryInfo   bool
		mockGetInfoErr      error
		callGetUpgradeInfo  bool
		callUpgradeBinary   bool
		mockUpgradeInfo     model.BinaryUpgradeInfo
		mockUpgradeErr      error
		expectedErr         string
		expectedStdOut      string
	}{
		"success": {
			callUpgradeBinary: true,
			mockUpgradeInfo:   outdated,
			expectedStdOut:    "✓ tool  v1.0.0 → v1.1.0\n1 upgraded\n",
		},
		"success-up-to-date": {
			callUpgradeBinary: true,
			expectedStdOut:    "0 upgraded, 1 already up to date\n",
		},
		"success-dry-run": {
			dryRun:             true,
			callGetBinaryInfo:  true,
			callGetUpgradeInfo: true,
			mockUpgradeInfo:    outdated,
			expectedStdOut:     "- tool  v1.0.0 → v1.1.0\n1 to upgrade\n",
		},
		"error-dry-run": {
			dryRun:            true,
			callGetBinaryInfo: true,
			mockGetInfoErr:    toolchain.ErrBinaryNotFound,
			expectedErr:       `binary "tool" not found`,
			expectedStdOut:    "0 to upgrade, 1 failed\n",
		},
		"error-list-binaries": {
			mockListBinariesErr: errUnexpected,
			expectedErr:         "unexpected error",
		},
		"error-upgrade-binary": {
			callUpgradeBinary: true,
			mockUpgradeErr:    errUnexpected,
			expectedErr:       `error upgrading binary "tool": unexpected error`,
			expectedStdOut:    "0 upgraded, 1 failed\n",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			fs := systemmocks.NewFileSystem(t)
			binaryManager := managermocks.NewBinaryManager(t)

			fs.EXPECT().ListBinaries(workspace.GoBinPath()).
				Return([]string{path}, tc.mockListBinariesErr).
				Once()
			if tc.callGetBinaryInfo {
				binaryManager.EXPECT().BinaryInfo(path).Return(outdated.BinaryInfo, tc.mockGetInfoErr).Once()
			}
			if tc.callGetUpgradeInfo {
				binaryManager.EXPECT().BinaryUpgradeInfo(t.Context(), outdated.BinaryInfo, true).
					Return(tc.mockUpgradeInfo, nil).
					Once()
			}
			if tc.callUpgradeBinary {
				binaryManager.EXPECT().UpgradeBinary(t.Context(), path, true, mock.AnythingOfType("func(string)")).
					Return(tc.mockUpgradeInfo, tc.mockUpgradeErr).
					Once()
			}

			var stdOut bytes.Buffer
			gobin := gobin.NewGobin(binaryManager, fs, nil, &stdOut, false, false, workspace)
			assertError(t, tc.expectedErr, gobin.UpgradeBinaries(t.Context(), true, tc.dryRun, 2))
			assert.Equal(t, tc.expectedStdOut, stdOut.String())
		})
	}
}

// newWorkspace returns the workspace of the current user. It creates no files.
func newWorkspace(t *testing.T) system.Workspace {
	t.Helper()

	workspace, err := system.NewWorkspace(
		system.NewEnvironment(), system.GoEnv{}, nil, system.NewRuntime(""),
	)
	require.NoError(t, err)

	return workspace
}

// newBinaryInfo returns the info of a binary installed in /go/bin.
func newBinaryInfo(name, modulePath, version string) model.BinaryInfo {
	return model.BinaryInfo{
		Binary:   model.NewBinaryFromString(name),
		FullPath: "/go/bin/" + name,
		Module:   model.NewModule(modulePath, model.NewVersion(version)),
	}
}

// writer returns a writer that always fails if fail is true, or else the given one.
func writer(w io.Writer, fail bool) io.Writer {
	if fail {
		return errorWriter{}
	}

	return w
}

// assertError checks the message of an error, or that there is none if the
// message is empty.
func assertError(t *testing.T, expected string, err error) {
	t.Helper()

	if expected == "" {
		assert.NoError(t, err)
		return
	}

	assert.EqualError(t, err, expected)
}
