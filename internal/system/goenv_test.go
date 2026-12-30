package system_test

import (
	"errors"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/brunoribeiro127/gobin/internal/system"
	"github.com/brunoribeiro127/gobin/internal/system/mocks"
)

func TestNewGoEnv(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		output        string
		outputErr     error
		expectedGoEnv system.GoEnv
		expectedErr   string
	}{
		"success": {
			output:        `{"GOBIN":"/bin","GOPATH":"/go","GOVERSION":"go1.27.0"}`,
			expectedGoEnv: system.GoEnv{BinPath: "/bin", Path: "/go", Version: "go1.27.0"},
		},
		"error-go-not-found": {
			outputErr:   &exec.Error{Name: "go", Err: exec.ErrNotFound},
			expectedErr: system.ErrGoNotFound.Error(),
		},
		"error-running-go": {
			outputErr:   errors.New("unexpected error"),
			expectedErr: "unexpected error",
		},
		"error-parsing-response": {
			expectedErr: "unexpected end of JSON input",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			execOutput := mocks.NewExecOutput(t)
			execOutput.EXPECT().Output().Return([]byte(tc.output), tc.outputErr).Once()

			execCmd := mocks.NewExec(t)
			execCmd.EXPECT().Output(t.Context(), "go", []string{"env", "-json", "GOBIN", "GOPATH", "GOVERSION"}).
				Return(execOutput).Once()

			goEnv, err := system.NewGoEnv(t.Context(), execCmd)
			assert.Equal(t, tc.expectedGoEnv, goEnv)
			if tc.expectedErr != "" {
				assert.EqualError(t, err, tc.expectedErr)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
