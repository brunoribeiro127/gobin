package model_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/brunoribeiro127/gobin/internal/model"
)

func TestNewPackage(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		pkg      string
		expected model.Package
	}{
		"latest": {
			pkg: "example.com/mockorg/mockproj",
			expected: model.NewPackageWithVersion(
				"example.com/mockorg/mockproj",
				model.NewLatestVersion(),
			),
		},
		"with-version": {
			pkg: "example.com/mockorg/mockproj@v1.2.3",
			expected: model.NewPackageWithVersion(
				"example.com/mockorg/mockproj",
				model.NewVersion("v1.2.3"),
			),
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			result := model.NewPackage(tc.pkg)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestPackage_GetBinaryName(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		pkg      string
		expected string
	}{
		"regular": {
			pkg:      "example.com/mockorg/mockproj",
			expected: "mockproj",
		},
		"with-version": {
			pkg:      "example.com/mockorg/mockproj@v1.2.3",
			expected: "mockproj",
		},
		"with-version-and-path-version": {
			pkg:      "example.com/mockorg/mockproj/v2@v2.3.1",
			expected: "mockproj",
		},
		"v1-is-not-a-path-version": {pkg: "example.com/mockorg/mockproj/v1", expected: "v1"},
		"gopkg-in":                 {pkg: "gopkg.in/mockproj.v2", expected: "mockproj.v2"},
		"single-part":              {pkg: "v2", expected: "v2"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			result := model.NewPackage(tc.pkg).GetBinaryName()
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestPackage_IsValid(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		pkg      string
		expected bool
	}{
		"valid-regular": {
			pkg:      "example.com/mockorg/mockproj",
			expected: true,
		},
		"valid-with-version": {
			pkg:      "example.com/mockorg/mockproj@v1.2.3",
			expected: true,
		},
		"empty-path": {
			pkg:      "",
			expected: false,
		},
		"valid-with-branch": {
			pkg:      "example.com/mockorg/mockproj@main",
			expected: true,
		},
		"empty-version": {
			pkg:      "example.com/mockorg/mockproj@",
			expected: false,
		},
		"several-versions": {
			pkg:      "example.com/mockorg/mockproj@v1.2.3@main",
			expected: false,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			result := model.NewPackage(tc.pkg).IsValid()
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestPackage_String(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		pkg      string
		expected string
	}{
		"regular": {
			pkg:      "example.com/mockorg/mockproj",
			expected: "example.com/mockorg/mockproj@latest",
		},
		"with-version": {
			pkg:      "example.com/mockorg/mockproj@v1.2.3",
			expected: "example.com/mockorg/mockproj@v1.2.3",
		},
		"with-latest-version": {
			pkg:      "example.com/mockorg/mockproj@v1.2.3",
			expected: "example.com/mockorg/mockproj@v1.2.3",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			result := model.NewPackage(tc.pkg).String()
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestPackage_GetLinkName(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		version  string
		kind     model.Kind
		expected string
		known    bool
	}{
		"latest-kind-latest": {"latest", model.KindLatest, "tool", true},
		"latest-kind-major":  {"latest", model.KindMajor, "", false},
		"latest-kind-minor":  {"latest", model.KindMinor, "", false},
		"major-kind-major":   {"v1", model.KindMajor, "tool-v1", true},
		"major-kind-minor":   {"v1", model.KindMinor, "", false},
		"minor-kind-major":   {"v1.2", model.KindMajor, "tool-v1", true},
		"minor-kind-minor":   {"v1.2", model.KindMinor, "tool-v1.2", true},
		"patch-kind-minor":   {"v1.2.3", model.KindMinor, "tool-v1.2", true},
		"branch-kind-latest": {"main", model.KindLatest, "tool", true},
		"branch-kind-major":  {"main", model.KindMajor, "", false},
		"branch-kind-minor":  {"release-1.2", model.KindMinor, "", false},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			link, known := model.NewPackage("example.com/tool@"+tc.version).GetLinkName("tool", tc.kind)
			assert.Equal(t, tc.expected, link)
			assert.Equal(t, tc.known, known)
		})
	}
}

func TestPackage_IsSameTool(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		pkg      string
		other    string
		expected bool
	}{
		"same-package": {pkg: "example.com/tool/cmd/tool", other: "example.com/tool/cmd/tool", expected: true},
		"other-major": {
			pkg:      "example.com/tool/cmd/tool",
			other:    "example.com/tool/v2/cmd/tool@v2.1.0",
			expected: true,
		},
		"other-module":    {pkg: "example.com/tool/cmd/tool", other: "example.com/other/cmd/tool"},
		"other-directory": {pkg: "example.com/tool/cmd/tool", other: "example.com/tool/cmd/other"},
		"other-major-gopkg-in": {
			pkg: "gopkg.in/tool.v2/cmd/tool", other: "gopkg.in/tool.v3/cmd/tool", expected: true,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.expected, model.NewPackage(tc.pkg).IsSameTool(model.NewPackage(tc.other)))
		})
	}
}
