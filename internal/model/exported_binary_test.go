package model_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/brunoribeiro127/gobin/internal/model"
)

func TestNewExportedBinary(t *testing.T) {
	t.Parallel()

	const pkg = "example.com/org/tool"

	cases := map[string]struct {
		name        string
		installPath string
		tags        model.Tags
		expected    string
	}{
		"default":     {"tool", "/internal/tool@v1.2.3", nil, pkg + "@v1.2.3"},
		"major":       {"tool-v1", "/internal/tool@v1.2.3", nil, pkg + "@v1.2.3 --kind major"},
		"custom-name": {"mytool", "/internal/mytool@v1.2.3", nil, pkg + "@v1.2.3 --name mytool"},
		"build-tags": {
			"tool",
			"/internal/tool@v1.2.3",
			model.Tags{"sqlite", "json"},
			pkg + "@v1.2.3 --tags sqlite,json",
		},
		"custom-name-minor": {
			"mytool-v1.2", "/internal/mytool@v1.2.3", nil, pkg + "@v1.2.3 --name mytool --kind minor",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			bin := model.NewExportedBinary(model.BinaryInfo{
				Binary:      model.NewBinaryFromString(tc.name),
				InstallPath: tc.installPath,
				IsManaged:   true,
				PackagePath: pkg,
				Tags:        tc.tags,
				Module:      model.NewModule(pkg, model.NewVersion("v1.2.3")),
			})
			assert.Equal(t, tc.expected, bin.String())
		})
	}
}

func TestParseExportedBinary(t *testing.T) {
	t.Parallel()

	pkg := model.NewPackage("example.com/tool@v1.2.3")

	cases := map[string]struct {
		line        string
		expected    model.ExportedBinary
		expectedErr string
	}{
		"success-default": {
			line:     "example.com/tool@v1.2.3",
			expected: model.ExportedBinary{Package: pkg, Kind: model.KindLatest},
		},
		"success-all-flags": {
			line: "example.com/tool@v1.2.3 --name mytool --kind minor --tags sqlite,json",
			expected: model.ExportedBinary{
				Package: pkg,
				Name:    "mytool",
				Kind:    model.KindMinor,
				Tags:    model.Tags{"sqlite", "json"},
			},
		},
		"error-empty":           {line: "", expectedErr: "missing package"},
		"error-flag-first":      {line: "--kind major", expectedErr: "invalid package: --kind"},
		"error-invalid-package": {line: "example.com/tool@", expectedErr: "invalid package: example.com/tool@"},
		"error-two-packages": {
			line: "example.com/tool example.com/other", expectedErr: `unexpected "example.com/other"`,
		},
		"error-unknown-flag": {
			line: "example.com/tool --all", expectedErr: "flag provided but not defined: -all",
		},
		"error-invalid-kind": {line: "example.com/tool --kind patch", expectedErr: `invalid kind "patch"`},
		"error-invalid-name": {line: "example.com/tool --name a/b", expectedErr: "invalid name"},
		"error-invalid-tag":  {line: "example.com/tool --tags a;b", expectedErr: `invalid build tag "a;b"`},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			bin, err := model.ParseExportedBinary(tc.line)
			if tc.expectedErr != "" {
				require.ErrorContains(t, err, tc.expectedErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.expected, bin)
			assert.Equal(t, tc.line, bin.String())
		})
	}
}

func TestExportedBinary_LinkName(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		pkg      string
		name     string
		kind     model.Kind
		expected string
		known    bool
	}{
		"default":           {"example.com/tool@v1.2.3", "", model.KindLatest, "tool", true},
		"major":             {"example.com/tool@v1.2.3", "", model.KindMajor, "tool-v1", true},
		"custom-name-minor": {"example.com/tool@v1.2.3", "mytool", model.KindMinor, "mytool-v1.2", true},
		"version-not-known": {"example.com/tool", "", model.KindMajor, "tool", false},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			bin := model.ExportedBinary{Package: model.NewPackage(tc.pkg), Name: tc.name, Kind: tc.kind}
			link, known := bin.LinkName()
			assert.Equal(t, tc.expected, link)
			assert.Equal(t, tc.known, known)
		})
	}
}
