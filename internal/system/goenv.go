package system

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
)

// ErrGoNotFound indicates the go command is not installed.
var ErrGoNotFound = errors.New("go command not found, install it from https://go.dev/dl")

// GoEnv holds the settings of the installed go command.
type GoEnv struct {
	// BinPath is the value of GOBIN, which can be empty.
	BinPath string `json:"GOBIN"`
	// Path is the value of GOPATH, which can have several directories.
	Path string `json:"GOPATH"`
	// Version is the Go version, such as go1.27.0.
	Version string `json:"GOVERSION"`
}

// NewGoEnv reads the settings from go env, which uses the environment variables
// and the values saved with go env -w. It fails if the go command is not
// installed.
func NewGoEnv(ctx context.Context, execCmd Exec) (GoEnv, error) {
	output, err := execCmd.Output(ctx, "go", "env", "-json", "GOBIN", "GOPATH", "GOVERSION").Output()
	if errors.Is(err, exec.ErrNotFound) {
		return GoEnv{}, ErrGoNotFound
	} else if err != nil {
		return GoEnv{}, err
	}

	var goEnv GoEnv
	err = json.Unmarshal(output, &goEnv)

	return goEnv, err
}
