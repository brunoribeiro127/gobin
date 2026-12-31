package system

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Exec is the interface for creating commands to be executed.
type Exec interface {
	Run(ctx context.Context, name string, args ...string) ExecRun
	Output(ctx context.Context, name string, args ...string) ExecOutput
}

// ExecRun is an interface that represents a command that can be run and inject
// environment variables.
type ExecRun interface {
	// Run runs the command and calls onOutput with each line it prints.
	Run(onOutput func(line string)) error
	InjectEnv(env ...string)
}

// ExecOutput is an interface that represents a command that can be run and
// returns its standard output. If the command fails, the error includes its
// standard error.
type ExecOutput interface {
	Output() ([]byte, error)
}

// execCmd is the default implementation of the Exec interface.
type execCmd struct{}

// NewExec creates a new Exec.
func NewExec() Exec {
	return &execCmd{}
}

// Run creates a new ExecRun that runs a command.
func (e *execCmd) Run(ctx context.Context, name string, args ...string) ExecRun {
	return NewExecRun(ctx, name, args...)
}

// Output creates a new ExecOutput that runs a command.
func (e *execCmd) Output(ctx context.Context, name string, args ...string) ExecOutput {
	return NewExecOutput(ctx, name, args...)
}

// execRun is the default implementation of ExecRun that runs a command.
type execRun struct {
	cmd *exec.Cmd
}

// NewExecRun creates a new ExecRun that runs a command.
func NewExecRun(
	ctx context.Context,
	name string,
	args ...string,
) ExecRun {
	return &execRun{
		cmd: newCmd(ctx, name, args...),
	}
}

// Run runs the command and calls onOutput with each line it prints to the
// standard output or error. It returns the error if the command fails.
func (e *execRun) Run(onOutput func(line string)) error {
	output := &lineWriter{onLine: onOutput}
	e.cmd.Stdout = output
	e.cmd.Stderr = output

	err := e.cmd.Run()
	if len(output.partial) > 0 {
		onOutput(string(output.partial))
	}

	return err
}

// InjectEnv injects environment variables into the command.
func (e *execRun) InjectEnv(env ...string) {
	e.cmd.Env = append(e.cmd.Env, env...)
}

// lineWriter is a writer that calls a function with each complete line.
type lineWriter struct {
	onLine  func(line string)
	partial []byte
}

// Write calls the function with the lines completed by the data.
func (w *lineWriter) Write(data []byte) (int, error) {
	w.partial = append(w.partial, data...)
	for {
		line, rest, found := bytes.Cut(w.partial, []byte("\n"))
		if !found {
			return len(data), nil
		}

		w.onLine(strings.TrimSuffix(string(line), "\r"))
		w.partial = rest
	}
}

// execOutput is the default implementation of ExecOutput that
// runs a command and returns its standard output.
type execOutput struct {
	cmd *exec.Cmd
}

// NewExecOutput creates a new ExecOutput that runs a command.
func NewExecOutput(
	ctx context.Context,
	name string,
	args ...string,
) ExecOutput {
	return &execOutput{
		cmd: newCmd(ctx, name, args...),
	}
}

// Output runs the command and returns its standard output. If the command fails,
// the error includes its standard error.
func (e *execOutput) Output() ([]byte, error) {
	output, err := e.cmd.Output()
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		if stderr := strings.TrimSpace(string(exitErr.Stderr)); stderr != "" {
			err = fmt.Errorf("%w: %s", err, stderr)
		}
	}

	return output, err
}

// newCmd creates a command with the environment variables of the current
// process. It runs in the root directory, because a Go project in the working
// directory, or above it, changes how go commands behave.
func newCmd(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = filepath.VolumeName(os.TempDir()) + string(filepath.Separator)
	cmd.Env = os.Environ()

	return cmd
}
