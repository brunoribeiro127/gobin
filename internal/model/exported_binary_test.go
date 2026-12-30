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
		expected    string
	}{
		"default":     {"tool", "/internal/tool@v1.2.3", pkg + "@v1.2.3"},
		"major":       {"tool-v1", "/internal/tool@v1.2.3", pkg + "@v1.2.3 --kind major"},
		"custom-name": {"mytool", "/internal/mytool@v1.2.3", pkg + "@v1.2.3 --name mytool"},
		"custom-name-minor": {
			"mytool-v1.2", "/internal/mytool@v1.2.3", pkg + "@v1.2.3 --name mytool --kind minor",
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
				Module:      model.NewModule(pkg, model.NewVersion("v1.2.3")),
			})
			assert.Equal(t, tc.expected, bin.String())

			link, known := bin.LinkName()
			assert.True(t, known)
			assert.Equal(t, tc.name, link)

			parsed, err := model.ParseExportedBinary(bin.String())
			require.NoError(t, err)
			assert.Equal(t, bin, parsed)
		})
	}
}

func TestParseExportedBinary_Errors(t *testing.T) {
	t.Parallel()

	cases := map[string]struct{ line, expectedErr string }{
		"empty":           {"", "missing package"},
		"flag-first":      {"--kind major", "invalid package: --kind"},
		"invalid-package": {"example.com/tool@", "invalid package: example.com/tool@"},
		"two-packages":    {"example.com/tool example.com/other", `unexpected "example.com/other"`},
		"unknown-flag":    {"example.com/tool --all", "flag provided but not defined: -all"},
		"invalid-kind":    {"example.com/tool --kind patch", `invalid kind "patch"`},
		"invalid-name":    {"example.com/tool --name a/b", "invalid name"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := model.ParseExportedBinary(tc.line)
			assert.ErrorContains(t, err, tc.expectedErr)
		})
	}
}

func TestExportedBinary_LinkName_NotKnownYet(t *testing.T) {
	t.Parallel()

	bin, err := model.ParseExportedBinary("example.com/org/tool --kind major")
	require.NoError(t, err)

	link, known := bin.LinkName()
	assert.False(t, known)
	assert.Equal(t, "tool", link)
}
