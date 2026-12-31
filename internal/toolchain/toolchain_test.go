package toolchain_test

import (
	"context"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime/debug"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/brunoribeiro127/gobin/internal/model"
	"github.com/brunoribeiro127/gobin/internal/system"
	systemmocks "github.com/brunoribeiro127/gobin/internal/system/mocks"
	"github.com/brunoribeiro127/gobin/internal/toolchain"
)

func TestGoToolchain_BuildInfo(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		path              string
		mockReadFile      *buildinfo.BuildInfo
		mockReadFileErr   error
		expectedBuildInfo *buildinfo.BuildInfo
		expectedErr       error
	}{
		"success": {
			path: "/home/user/go/bin/mockproj",
			mockReadFile: &buildinfo.BuildInfo{
				Main: debug.Module{
					Path: "example.com/mockorg/mockproj",
				},
			},
			expectedBuildInfo: &buildinfo.BuildInfo{
				Main: debug.Module{
					Path: "example.com/mockorg/mockproj",
				},
			},
		},
		"error-binary-not-found": {
			path:            "/home/user/go/bin/mockproj",
			mockReadFileErr: os.ErrNotExist,
			expectedErr:     toolchain.ErrBinaryNotFound,
		},
		"error-reading-build-info": {
			path:            "/home/user/go/bin/mockproj",
			mockReadFileErr: &os.PathError{Op: "open", Path: "mockproj", Err: os.ErrPermission},
			expectedErr:     &os.PathError{Op: "open", Path: "mockproj", Err: os.ErrPermission},
		},
		"error-not-go-binary": {
			path:            "/home/user/go/bin/mockproj",
			mockReadFileErr: errors.New("unrecognized file format"),
			expectedErr:     toolchain.ErrNotGoBinary,
		},
		"error-binary-built-without-go-modules": {
			path:         "/home/user/go/bin/mockproj",
			mockReadFile: &buildinfo.BuildInfo{},
			expectedErr:  toolchain.ErrBinaryBuiltWithoutGoModules,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			info := systemmocks.NewBuildInfo(t)

			info.EXPECT().Read(tc.path).
				Return(tc.mockReadFile, tc.mockReadFileErr).
				Once()

			toolchain := toolchain.NewGoToolchain(info, nil, nil)
			buildInfo, err := toolchain.BuildInfo(tc.path)
			assert.Equal(t, tc.expectedBuildInfo, buildInfo)
			assert.Equal(t, tc.expectedErr, err)
		})
	}
}

func TestGoToolchain_LatestModuleVersion(t *testing.T) {
	t.Parallel()

	makeExecCmdOutput := func(t *testing.T, modFile string, version string) []byte {
		t.Helper()

		wd, err := os.Getwd()
		require.NoError(t, err)
		testFile := filepath.Join(wd, "testdata", modFile)
		bytes, err := json.Marshal(map[string]string{"GoMod": testFile, "Version": version})
		require.NoError(t, err)
		return bytes
	}

	cases := map[string]struct {
		module            model.Module
		mockExecCmdOutput []byte
		mockExecCmdErr    error
		expectedModule    model.Module
		expectedErr       error
	}{
		"success-latest": {
			module:            model.NewLatestModule("example.com/mockorg/mockproj"),
			mockExecCmdOutput: makeExecCmdOutput(t, "go.mod", "v0.1.0"),
			expectedModule:    model.NewModule("example.com/mockorg/mockproj", model.NewVersion("v0.1.0")),
		},
		"success-latest-module-path-update": {
			module:            model.NewLatestModule("example.com/mockorg/mockproj"),
			mockExecCmdOutput: makeExecCmdOutput(t, "new.go.mod", "v0.1.0"),
			expectedModule:    model.NewModule("example.com/newmockorg/newmockproj", model.NewVersion("v0.1.0")),
		},
		"success-specific-major-version": {
			module:            model.NewModule("example.com/mockorg/mockproj", model.NewVersion("v1")),
			mockExecCmdOutput: makeExecCmdOutput(t, "go.mod", "v1.0.0"),
			expectedModule:    model.NewModule("example.com/mockorg/mockproj", model.NewVersion("v1.0.0")),
		},
		"success-specific-minor-version": {
			module:            model.NewModule("example.com/mockorg/mockproj", model.NewVersion("v1.1")),
			mockExecCmdOutput: makeExecCmdOutput(t, "go.mod", "v1.1.0"),
			expectedModule:    model.NewModule("example.com/mockorg/mockproj", model.NewVersion("v1.1.0")),
		},
		"error-module-not-found": {
			module:         model.NewLatestModule("example.com/mockorg/mockproj"),
			mockExecCmdErr: errors.New("exit status 1: no matching versions for query"),
			expectedErr:    toolchain.ErrModuleNotFound,
		},
		"error-getting-latest-version": {
			module:         model.NewLatestModule("example.com/mockorg/mockproj"),
			mockExecCmdErr: errors.New("exit status 1: unexpected error"),
			expectedErr:    errors.New("exit status 1: unexpected error"),
		},
		"error-parsing-module-latest-version-response": {
			module: model.NewLatestModule("example.com/mockorg/mockproj"),
			mockExecCmdOutput: func() []byte {
				return []byte(``)
			}(),
			expectedErr: errors.New("parsing latest module version: unexpected end of JSON input"),
		},
		"error-reading-go-mod-file": {
			module: model.NewLatestModule("example.com/mockorg/mockproj"),
			mockExecCmdOutput: func() []byte {
				return []byte(`{"GoMod":"./go.mod","Version":"v0.1.0"}`)
			}(),
			expectedErr: &os.PathError{Op: "open", Path: "./go.mod", Err: syscall.ENOENT},
		},
		"error-go-mod-file-not-available": {
			module: model.NewLatestModule("example.com/mockorg/mockproj"),
			mockExecCmdOutput: func() []byte {
				return []byte(`{"Version":"v0.1.0"}`)
			}(),
			expectedErr: toolchain.ErrGoModFileNotAvailable,
		},
		"error-parsing-go-mod-file": {
			module:            model.NewLatestModule("example.com/mockorg/mockproj"),
			mockExecCmdOutput: makeExecCmdOutput(t, "invalid.go.mod", ""),
			expectedErr:       errors.New("go.mod:1: unknown directive: invalid"),
		},
		"error-module-info-not-available": {
			module:            model.NewLatestModule("example.com/mockorg/mockproj"),
			mockExecCmdOutput: makeExecCmdOutput(t, "empty.go.mod", ""),
			expectedErr:       toolchain.ErrModuleInfoNotAvailable,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			exec := systemmocks.NewExec(t)
			execOutput := systemmocks.NewExecOutput(t)

			exec.EXPECT().Output(
				t.Context(),
				"go",
				[]string{"list", "-m", "-json", tc.module.String()},
			).Return(execOutput).Once()

			execOutput.EXPECT().Output().
				Return(tc.mockExecCmdOutput, tc.mockExecCmdErr).
				Once()

			toolchain := toolchain.NewGoToolchain(nil, exec, nil)
			module, err := toolchain.LatestModuleVersion(t.Context(), tc.module)
			assert.Equal(t, tc.expectedModule, module)
			if tc.expectedErr != nil {
				assert.EqualError(t, err, tc.expectedErr.Error())
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestGoToolchain_ModuleInfo(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		mockExecCmdOutput  string
		mockExecCmdErr     error
		expectedModuleInfo model.ModuleInfo
		expectedErr        error
	}{
		"success": {
			mockExecCmdOutput: `{"Version":"v0.1.0"}`,
		},
		"success-all-info": {
			mockExecCmdOutput: `{
				"Retracted":["loses data","wrong license"],
				"Deprecated":"use another module",
				"Origin":{"VCS":"git","URL":"https://example.com/mockorg/mockproj"}
			}`,
			expectedModuleInfo: model.ModuleInfo{
				Retracted:  "loses data; wrong license",
				Deprecated: "use another module",
				Origin:     &model.ModuleOrigin{VCS: "git", URL: "https://example.com/mockorg/mockproj"},
			},
		},
		"error-module-not-found": {
			mockExecCmdErr: errors.New("exit status 1: not found"),
			expectedErr:    toolchain.ErrModuleNotFound,
		},
		"error-listing-module": {
			mockExecCmdErr: errors.New("exit status 1: unexpected error"),
			expectedErr:    errors.New("exit status 1: unexpected error"),
		},
		"error-parsing-response": {
			expectedErr: errors.New("parsing module info: unexpected end of JSON input"),
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			execCmd := systemmocks.NewExec(t)
			execOutput := systemmocks.NewExecOutput(t)

			execCmd.EXPECT().Output(
				t.Context(),
				"go",
				[]string{"list", "-m", "-json", "-u", "-retracted", "example.com/mockorg/mockproj@v0.1.0"},
			).Return(execOutput).Once()

			execOutput.EXPECT().Output().
				Return([]byte(tc.mockExecCmdOutput), tc.mockExecCmdErr).
				Once()

			toolchain := toolchain.NewGoToolchain(nil, execCmd, nil)
			info, err := toolchain.ModuleInfo(
				t.Context(), model.NewModule("example.com/mockorg/mockproj", model.NewVersion("v0.1.0")),
			)
			assert.Equal(t, tc.expectedModuleInfo, info)
			if tc.expectedErr != nil {
				assert.EqualError(t, err, tc.expectedErr.Error())
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestGoToolchain_Install(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		path             string
		pkg              model.Package
		tags             model.Tags
		rebuild          bool
		mockExecCmdArgs  []string
		mockExecCmdErr   error
		mockOutput       []string
		expectedStatuses []string
		expectedErr      error
	}{
		"success": {
			path: "/home/user/.gobin/.tmp/mockproj-1234567890",
			pkg: model.NewPackageWithVersion(
				"example.com/mockorg/mockproj/cmd/mockproj",
				model.NewVersion("v0.1.0"),
			),
			rebuild: false,
			mockExecCmdArgs: []string{
				"install",
				"-v",
				"example.com/mockorg/mockproj/cmd/mockproj@v0.1.0",
			},
		},
		"success-rebuild": {
			path: "/home/user/.gobin/.tmp/mockproj-1234567890",
			pkg: model.NewPackageWithVersion(
				"example.com/mockorg/mockproj/cmd/mockproj",
				model.NewVersion("v0.1.0"),
			),
			rebuild: true,
			mockExecCmdArgs: []string{
				"install",
				"-v",
				"-a",
				"example.com/mockorg/mockproj/cmd/mockproj@v0.1.0",
			},
		},
		"success-tags": {
			path:            "/tmp/proj",
			pkg:             model.NewPackage("example.com/proj@v0.1.0"),
			tags:            model.Tags{"sqlite", "json"},
			mockExecCmdArgs: []string{"install", "-v", "-tags=sqlite,json", "example.com/proj@v0.1.0"},
		},
		"success-progress": {
			path:            "/tmp/proj",
			pkg:             model.NewPackage("example.com/proj@v0.1.0"),
			mockExecCmdArgs: []string{"install", "-v", "example.com/proj@v0.1.0"},
			mockOutput:      []string{"go: downloading example.com/proj v0.1.0", "internal/abi", "example.com/proj"},
			expectedStatuses: []string{
				"downloading example.com/proj v0.1.0", "compiling (1 packages)", "compiling (2 packages)",
			},
		},
		"error-with-output": {
			path:             "/tmp/proj",
			pkg:              model.NewPackage("example.com/proj@v0.1.0"),
			mockExecCmdArgs:  []string{"install", "-v", "example.com/proj@v0.1.0"},
			mockOutput:       []string{"example.com/proj", "# example.com/proj", "main.go:1:1: syntax error"},
			mockExecCmdErr:   errors.New("exit status 1"),
			expectedStatuses: []string{"compiling (1 packages)"},
			expectedErr:      errors.New("exit status 1\n# example.com/proj\nmain.go:1:1: syntax error"),
		},
		"error-installing-binary": {
			path: "/home/user/.gobin/.tmp/mockproj-1234567890",
			pkg: model.NewPackageWithVersion(
				"example.com/mockorg/mockproj/cmd/mockproj",
				model.NewVersion("v0.1.0"),
			),
			rebuild: false,
			mockExecCmdArgs: []string{
				"install",
				"-v",
				"example.com/mockorg/mockproj/cmd/mockproj@v0.1.0",
			},
			mockExecCmdErr: errors.New("unexpected error"),
			expectedErr:    errors.New("unexpected error"),
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			exec := systemmocks.NewExec(t)
			execRun := systemmocks.NewExecRun(t)

			exec.EXPECT().Run(
				t.Context(),
				"go",
				tc.mockExecCmdArgs,
			).Return(execRun).Once()

			execRun.EXPECT().Run(mock.AnythingOfType("func(string)")).RunAndReturn(func(onOutput func(string)) error {
				for _, line := range tc.mockOutput {
					onOutput(line)
				}

				return tc.mockExecCmdErr
			}).Once()
			execRun.EXPECT().InjectEnv([]string{"GOBIN=" + tc.path}).Once()

			toolchain := toolchain.NewGoToolchain(nil, exec, nil)
			var statuses []string
			err := toolchain.Install(t.Context(), tc.path, tc.pkg, tc.tags, tc.rebuild, func(status string) {
				statuses = append(statuses, status)
			})
			assert.Equal(t, append([]string{"preparing"}, tc.expectedStatuses...), statuses)
			if tc.expectedErr != nil {
				assert.EqualError(t, err, tc.expectedErr.Error())
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestGoToolchain_VulnCheck(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		path              string
		mockExecCmdOutput []byte
		mockExecCmdErr    error
		expectedVulns     []model.Vulnerability
		expectedErr       error
	}{
		"success-filter-vulns-by-affected-status": {
			path: "/home/user/go/bin/mockproj",
			mockExecCmdOutput: func() []byte {
				return []byte(`{
					"statements":[
						{
							"vulnerability":{
								"@id":"https://pkg.go.dev/vuln/GO-2025-3754",
								"name":"GO-2025-3754"
							},
							"products":[{"subcomponents":[{"@id":"pkg:golang/golang.org%2Fx%2Fnet@v0.62.0"}]}],
							"status":"affected"
						},
						{
							"vulnerability":{
								"@id":"https://pkg.go.dev/vuln/GO-2026-7051",
								"name":"GO-2026-7051"
							},
							"products":[{"subcomponents":[
								{"@id":"pkg:golang/golang.org%2Fx%2Fnet@v0.62.0"},
								{"@id":"pkg:golang/stdlib@v1.27.4"}
							]}],
							"status":"affected"
						},
						{
							"vulnerability":{
								"@id":"https://pkg.go.dev/vuln/GO-2022-0646",
								"name":"GO-2022-0646"
							},
							"status":"not_affected"
						}
					]
				}`)
			}(),
			expectedVulns: []model.Vulnerability{
				{
					ID:  "GO-2025-3754",
					URL: "https://pkg.go.dev/vuln/GO-2025-3754",
				},
				{
					ID:       "GO-2026-7051",
					URL:      "https://pkg.go.dev/vuln/GO-2026-7051",
					InStdlib: true,
				},
			},
		},
		"error-running-govulncheck-command": {
			path:           "/home/user/go/bin/mockproj",
			mockExecCmdErr: errors.New("exit status 1: unexpected error"),
			expectedErr:    errors.New("exit status 1: unexpected error"),
		},
		"error-parsing-govulncheck-response": {
			path:              "/home/user/go/bin/mockproj",
			mockExecCmdOutput: []byte(``),
			expectedErr:       errors.New("parsing govulncheck response: unexpected end of JSON input"),
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			execCmd := systemmocks.NewExecOutput(t)
			execCmd.EXPECT().Output().
				Return(tc.mockExecCmdOutput, tc.mockExecCmdErr).
				Once()

			execCmdFunc := func(_ context.Context, args ...string) system.ExecOutput {
				assert.Equal(t, []string{"-mode", "binary", "-format", "openvex", tc.path}, args)
				return execCmd
			}

			toolchain := toolchain.NewGoToolchain(nil, nil, execCmdFunc)
			vulns, err := toolchain.VulnCheck(t.Context(), tc.path)
			assert.Equal(t, tc.expectedVulns, vulns)
			if tc.expectedErr != nil {
				assert.EqualError(t, err, tc.expectedErr.Error())
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
