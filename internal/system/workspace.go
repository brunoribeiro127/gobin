package system

import (
	"fmt"
	"path/filepath"
)

// internalDirPerm gives only the owner access to the internal directories.
const internalDirPerm = 0700

// Workspace is an interface that provides methods to interact with the workspace.
type Workspace interface {
	// GoBinPath returns the Go binary path.
	GoBinPath() string
	// InternalBasePath returns the internal base directory.
	InternalBasePath() string
	// InternalBinPath returns the internal binary directory.
	InternalBinPath() string
	// StatePath returns the path of the state file.
	StatePath() string
	// InternalTempPath returns the internal temporary directory.
	InternalTempPath() string
	// Initialize initializes the workspace.
	Initialize() error
}

// workspace is the default implementation of the Workspace interface.
type workspace struct {
	goBinPath        string
	internalBasePath string
	internalBinPath  string
	internalTempPath string

	env     Environment
	fs      FileSystem
	runtime Runtime
}

// NewWorkspace creates a new workspace. It returns an error if the workspace
// initialization fails.
func NewWorkspace(
	env Environment,
	goEnv GoEnv,
	fs FileSystem,
	runtime Runtime,
) (Workspace, error) {
	w := &workspace{
		env:     env,
		fs:      fs,
		runtime: runtime,
	}

	homeDir, err := w.env.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("failed to get user home directory: %w", err)
	}

	w.loadGoBinPath(goEnv, homeDir)
	w.loadInternalPaths(homeDir)

	return w, nil
}

// GoBinPath returns the Go binary path.
func (w *workspace) GoBinPath() string {
	return w.goBinPath
}

// InternalBasePath returns the internal base directory.
func (w *workspace) InternalBasePath() string {
	return w.internalBasePath
}

// InternalBinPath returns the internal binary directory.
func (w *workspace) InternalBinPath() string {
	return w.internalBinPath
}

// InternalTempPath returns the internal temporary directory.
func (w *workspace) InternalTempPath() string {
	return w.internalTempPath
}

// StatePath returns the path of the state file.
func (w *workspace) StatePath() string {
	return filepath.Join(w.internalBasePath, "state.json")
}

// Initialize initializes the workspace. It creates the base, binary, and
// temporary directories. It returns an error if the directories cannot be
// created.
func (w *workspace) Initialize() error {
	for _, dir := range []string{w.internalBasePath, w.internalBinPath, w.internalTempPath} {
		if err := w.fs.CreateDir(dir, internalDirPerm); err != nil {
			return err
		}
	}

	return nil
}

// loadGoBinPath loads the Go binary path, which is where go install puts binaries.
func (w *workspace) loadGoBinPath(goEnv GoEnv, homeDir string) {
	if goEnv.BinPath != "" {
		w.goBinPath = goEnv.BinPath
		return
	}

	goPath := filepath.Join(homeDir, "go")
	if paths := filepath.SplitList(goEnv.Path); len(paths) > 0 {
		goPath = paths[0]
	}

	w.goBinPath = filepath.Join(goPath, "bin")
}

// loadInternalPaths loads the internal paths.
func (w *workspace) loadInternalPaths(homeDir string) {
	var baseDir, binDir, tmpDir string
	switch w.runtime.OS() {
	case OSWindows:
		baseDir = filepath.Join(homeDir, "AppData", "Local", "gobin")
		binDir = filepath.Join(baseDir, "bin")
		tmpDir = filepath.Join(baseDir, "tmp")
	default:
		baseDir = filepath.Join(homeDir, ".gobin")
		binDir = filepath.Join(baseDir, "bin")
		tmpDir = filepath.Join(baseDir, ".tmp")
	}

	w.internalBasePath = baseDir
	w.internalBinPath = binDir
	w.internalTempPath = tmpDir
}
