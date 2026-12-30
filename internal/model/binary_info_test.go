package model_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/brunoribeiro127/gobin/internal/model"
)

func TestBinaryInfo_IsSameTool(t *testing.T) {
	t.Parallel()

	newInfo := func(pkg, mod string) model.BinaryInfo {
		return model.BinaryInfo{PackagePath: pkg, Module: model.NewModule(mod, model.NewVersion("v1.0.0"))}
	}
	info := newInfo("example.com/tool/cmd/tool", "example.com/tool")

	cases := map[string]struct {
		other    model.BinaryInfo
		expected bool
	}{
		"other-major":   {other: newInfo("example.com/tool/v2/cmd/tool", "example.com/tool/v2"), expected: true},
		"moved-package": {other: newInfo("example.com/tool/tool", "example.com/tool"), expected: true},
		"moved-module":  {other: newInfo("example.com/tool/cmd/tool", "example.com/tool/cmd"), expected: true},
		"other-binary":  {other: newInfo("example.com/tool/cmd/other", "example.com/tool")},
		"other-module":  {other: newInfo("example.com/other/cmd/tool", "example.com/other")},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.expected, info.IsSameTool(tc.other))
		})
	}
}

func TestBinaryUpgradeInfo_GetUpgradePackage(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		binaryInfo model.BinaryUpgradeInfo
		expected   model.Package
	}{
		"same-module-package-paths": {
			binaryInfo: model.BinaryUpgradeInfo{
				BinaryInfo: model.BinaryInfo{
					PackagePath: "example.com/mockorg/mockproj",
					Module: model.Module{
						Path: "example.com/mockorg/mockproj",
					},
				},
				LatestModule: model.NewModule("example.com/mockorg/mockproj/v1", model.NewVersion("v1.0.0")),
			},
			expected: model.NewPackage("example.com/mockorg/mockproj@v1.0.0"),
		},
		"different-module-package-paths": {
			binaryInfo: model.BinaryUpgradeInfo{
				BinaryInfo: model.BinaryInfo{
					PackagePath: "example.com/mockorg/mockproj/cmd/mockproj",
					Module: model.Module{
						Path: "example.com/mockorg/mockproj",
					},
				},
				LatestModule: model.NewModule("example.com/mockorg/mockproj", model.NewVersion("v1.0.0")),
			},
			expected: model.NewPackage("example.com/mockorg/mockproj/cmd/mockproj@v1.0.0"),
		},
		"same-module-package-paths-major-version": {
			binaryInfo: model.BinaryUpgradeInfo{
				BinaryInfo: model.BinaryInfo{
					PackagePath: "example.com/mockorg/mockproj",
					Module: model.Module{
						Path: "example.com/mockorg/mockproj",
					},
				},
				LatestModule: model.NewModule("example.com/mockorg/mockproj/v2", model.NewVersion("v2.0.0")),
			},
			expected: model.NewPackage("example.com/mockorg/mockproj/v2@v2.0.0"),
		},
		"different-module-package-paths-major-version": {
			binaryInfo: model.BinaryUpgradeInfo{
				BinaryInfo: model.BinaryInfo{
					PackagePath: "example.com/mockorg/mockproj/cmd/mockproj",
					Module: model.Module{
						Path: "example.com/mockorg/mockproj",
					},
				},
				LatestModule: model.NewModule("example.com/mockorg/mockproj/v2", model.NewVersion("v2.0.0")),
			},
			expected: model.NewPackage("example.com/mockorg/mockproj/v2/cmd/mockproj@v2.0.0"),
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			result := tc.binaryInfo.GetUpgradePackage()
			assert.Equal(t, tc.expected, result)
		})
	}
}
