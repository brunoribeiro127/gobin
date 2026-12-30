package system_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/brunoribeiro127/gobin/internal/system"
)

func TestExecRun(t *testing.T) {
	t.Parallel()

	partial := filepath.Join(t.TempDir(), "main.go")
	source := "package main\n\nfunc main() { print(\"complete\\npartial\") }\n"
	require.NoError(t, os.WriteFile(partial, []byte(source), 0600))

	cases := map[string]struct {
		args          []string
		expectedLines []string
		expectedErr   string
	}{
		"success": {
			args:          []string{"env", "GOBIN", "GOFLAGS"},
			expectedLines: []string{"/bin/dir", ""},
		},
		"success-without-final-new-line": {
			args:          []string{"run", partial},
			expectedLines: []string{"complete", "partial"},
		},
		"error": {
			args:          []string{"unknown"},
			expectedLines: []string{"go unknown: unknown command", "Run 'go help' for usage."},
			expectedErr:   "exit status 2",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cmd := system.NewExec().Run(t.Context(), "go", tc.args...)
			cmd.InjectEnv("GOBIN=/bin/dir", "GOFLAGS=", "GOENV=off")

			var lines []string
			err := cmd.Run(func(line string) { lines = append(lines, line) })
			assert.Equal(t, tc.expectedLines, lines)
			if tc.expectedErr == "" {
				assert.NoError(t, err)
			} else {
				assert.EqualError(t, err, tc.expectedErr)
			}
		})
	}
}
