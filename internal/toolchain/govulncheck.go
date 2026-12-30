package toolchain

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"

	"golang.org/x/vuln/scan"

	"github.com/brunoribeiro127/gobin/internal/system"
)

// vulnDBEnvVar is the environment variable with the URL of the vulnerability
// database to use instead of the default one.
const vulnDBEnvVar = "GOVULNDB"

// ScanExecOutputFunc is a function that creates a new ExecOutput
// that runs the govulncheck command.
type ScanExecOutputFunc func(ctx context.Context, args ...string) system.ExecOutput

// scanExecOutput is the default implementation of ExecOutput that runs the
// govulncheck command.
type scanExecOutput struct {
	cmd    *scan.Cmd
	stdout *bytes.Buffer
	stderr *bytes.Buffer
}

// NewScanExecOutput creates a new ExecOutput. It uses the scan package to run the
// govulncheck command, injecting the environment variables from the current
// process. The GOVULNDB environment variable replaces the default vulnerability
// database.
func NewScanExecOutput(ctx context.Context, args ...string) system.ExecOutput {
	if db := os.Getenv(vulnDBEnvVar); db != "" {
		args = append([]string{"-db", db}, args...)
	}

	var stdout, stderr bytes.Buffer
	cmd := scan.Command(ctx, args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Env = os.Environ()

	return &scanExecOutput{cmd: cmd, stdout: &stdout, stderr: &stderr}
}

// Output runs the govulncheck command and returns its standard output. If the
// command fails, the error includes its standard error.
func (s *scanExecOutput) Output() ([]byte, error) {
	err := s.cmd.Start()
	if err == nil {
		err = s.cmd.Wait()
	}

	if stderr := strings.TrimSpace(s.stderr.String()); err != nil && stderr != "" {
		err = fmt.Errorf("%w: %s", err, stderr)
	}

	return s.stdout.Bytes(), err
}
