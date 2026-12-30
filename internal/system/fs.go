package system

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
)

// goBinDirPerm is the permission of the Go binary directory, if it is created.
const goBinDirPerm = 0750

// CleanupFunc is a function that cleans up a resource.
type CleanupFunc func() error

// FileSystem is the interface for the file system.
type FileSystem interface {
	// CreateDir creates a directory with the given path and permissions.
	CreateDir(path string, perm os.FileMode) error
	// CreateTempDir creates a temporary directory with the given path and pattern.
	CreateTempDir(dir, pattern string) (string, CleanupFunc, error)
	// IsInDir checks if the real file of a path is inside a directory.
	IsInDir(path, dir string) (bool, error)
	// ListBinaries lists the binaries in a directory.
	ListBinaries(path string) ([]string, error)
	// ListBrokenLinks lists the symlinks in a directory with a missing target.
	ListBrokenLinks(path string) ([]string, error)
	// LocateBinaryInPath locates a binary in the PATH environment variable.
	LocateBinaryInPath(name string) []string
	// Move moves a file or directory.
	Move(source, target string) error
	// MoveWithSymlink moves a file and leaves a symlink to it in the original path.
	MoveWithSymlink(source, target string) error
	// Remove removes a file or directory.
	Remove(path string) error
	// ReplaceSymlink replaces a symlink with a new source.
	ReplaceSymlink(source, target string) error
	// ResolvePath returns the real path of a file, following all symlinks.
	ResolvePath(path string) (string, error)
	// GetFileSize gets the size of a file in bytes, following symlinks.
	GetFileSize(path string) (int64, error)
	// GetSymlinkTarget gets the target of a symlink.
	GetSymlinkTarget(path string) (string, error)
}

// fileSystem is the default implementation of the FileSystem interface.
type fileSystem struct{}

// NewFileSystem creates a new file system.
func NewFileSystem() FileSystem {
	return &fileSystem{}
}

// CreateDir creates a directory with the given path and permissions. It returns
// an error if the directory cannot be created.
func (fs *fileSystem) CreateDir(path string, perm os.FileMode) error {
	return os.MkdirAll(path, perm)
}

// CreateTempDir creates a temporary directory with the given path and pattern.
// It returns the path to the temporary directory, a function to clean up the
// directory, and an error if the directory cannot be created.
func (fs *fileSystem) CreateTempDir(dir, pattern string) (string, CleanupFunc, error) {
	logger := slog.Default().With("dir", dir, "pattern", pattern)

	tempDir, err := os.MkdirTemp(dir, pattern)
	if err != nil {
		logger.Error("error while creating temp dir", "err", err)
		return "", nil, err
	}

	cleanup := func() error {
		if rmErr := os.RemoveAll(tempDir); rmErr != nil {
			logger.Error("error while removing temp dir", "err", rmErr)
			return rmErr
		}

		return nil
	}

	return tempDir, cleanup, nil
}

// IsInDir checks if the real file of a path, after following all symlinks, is
// inside a directory. It returns an error if any of them does not exist, or if
// they cannot be compared, such as paths in different Windows drives.
func (fs *fileSystem) IsInDir(path, dir string) (bool, error) {
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false, err
	}

	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false, err
	}

	rel, err := filepath.Rel(realDir, realPath)
	if err != nil {
		return false, err
	}

	return rel != "." && filepath.IsLocal(rel), nil
}

// ListBinaries lists the binaries in a directory. It returns an error if the
// directory cannot be read.
func (fs *fileSystem) ListBinaries(path string) ([]string, error) {
	logger := slog.Default().With("path", path)

	entries, err := os.ReadDir(path)
	if err != nil {
		logger.Error("error while listing directory", "err", err)
		return nil, err
	}

	binaries := make([]string, 0, len(entries))
	for _, entry := range entries {
		fullPath := filepath.Join(path, entry.Name())
		if fs.isBinary(fullPath) {
			binaries = append(binaries, fullPath)
		}
	}

	return binaries, nil
}

// ListBrokenLinks lists the symlinks in a directory with a missing target. It
// returns an error if the directory cannot be read.
func (fs *fileSystem) ListBrokenLinks(path string) ([]string, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}

	var links []string
	for _, entry := range entries {
		fullPath := filepath.Join(path, entry.Name())
		if _, statErr := os.Stat(fullPath); errors.Is(statErr, os.ErrNotExist) {
			links = append(links, fullPath)
		}
	}

	return links, nil
}

// LocateBinaryInPath locates a binary in the PATH environment variable. It
// returns a list of full paths to the binary, or an empty list if the binary is
// not found. A directory that is repeated, or linked from another one, counts
// only once.
func (fs *fileSystem) LocateBinaryInPath(name string) []string {
	locations := []string{}
	seen := map[string]bool{}

	path, _ := os.LookupEnv("PATH")
	for _, dir := range filepath.SplitList(path) {
		realDir, err := filepath.EvalSymlinks(filepath.Clean(dir))
		if err != nil || seen[realDir] {
			continue
		}
		seen[realDir] = true

		fullPath := filepath.Join(dir, name)
		if fs.isBinary(fullPath) {
			locations = append(locations, fullPath)
		}
	}

	return locations
}

// Move moves a file or directory. It returns an error if the file or directory
// cannot be moved.
func (fs *fileSystem) Move(source, target string) error {
	return os.Rename(source, target)
}

// MoveWithSymlink moves a file and leaves a symlink to it in the original path.
// It works across file systems. The original file is only replaced in the last
// step, so it is still there if anything fails.
func (fs *fileSystem) MoveWithSymlink(source, target string) error {
	logger := slog.Default().With("source", source, "target", target)

	_, statErr := os.Lstat(target)

	if err := copyFile(source, target); err != nil {
		logger.Error("error while copying file", "err", err)
		return err
	}

	if err := fs.ReplaceSymlink(target, source); err != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			_ = os.Remove(target)
		}

		return err
	}

	return nil
}

// Remove removes a file or directory. It returns an error if the file or
// directory cannot be removed.
func (fs *fileSystem) Remove(path string) error {
	return os.Remove(path)
}

// ReplaceSymlink replaces a symlink with a new source in a single step, so that
// the target never goes missing. It creates the target directory if needed. It
// returns an error if the symlink cannot be created.
func (fs *fileSystem) ReplaceSymlink(source, target string) error {
	logger := slog.Default().With("source", source, "target", target)

	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, goBinDirPerm); err != nil {
		logger.Error("error while creating symlink directory", "err", err)
		return err
	}

	err := replaceFile(target, func(tempPath string) error {
		return os.Symlink(source, tempPath)
	})
	if err != nil {
		logger.Error("error while replacing symlink", "err", err)
	}

	return err
}

// ResolvePath returns the real path of a file, following all symlinks. It
// returns an error if the file does not exist.
func (fs *fileSystem) ResolvePath(path string) (string, error) {
	return filepath.EvalSymlinks(path)
}

// GetFileSize gets the size of a file in bytes, following symlinks. It returns an
// error if the file does not exist.
func (fs *fileSystem) GetFileSize(path string) (int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}

	return info.Size(), nil
}

// GetSymlinkTarget gets the target of a symlink.
func (fs *fileSystem) GetSymlinkTarget(path string) (string, error) {
	return os.Readlink(path)
}

// isBinary checks if a path is a binary file. It returns true if the path is a
// regular file and executable for Unix, or if it is a Windows executable.
func (fs *fileSystem) isBinary(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}

	if runtime.GOOS == OSWindows {
		f, openErr := os.Open(path)
		if openErr != nil {
			return false
		}
		defer f.Close()

		var header [2]byte
		if _, readErr := f.Read(header[:]); readErr != nil {
			return false
		}

		return header[0] == 'M' && header[1] == 'Z'
	}

	return info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0
}

// copyFile copies an executable file, replacing the target in a single step.
func copyFile(source, target string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()

	info, err := in.Stat()
	if err != nil {
		return err
	}

	return replaceFile(target, func(tempPath string) error {
		out, createErr := os.OpenFile(tempPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
		if createErr != nil {
			return createErr
		}

		_, copyErr := io.Copy(out, in)

		return errors.Join(copyErr, out.Sync(), out.Close())
	})
}

// replaceFile creates a file with the create function in a temporary path and
// moves it to the target path. The temporary path is in the same directory, as
// files can only be moved in a single step within a file system.
func replaceFile(target string, create func(tempPath string) error) error {
	tempDir, err := os.MkdirTemp(filepath.Dir(target), ".gobin-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tempDir) }()

	tempPath := filepath.Join(tempDir, filepath.Base(target))
	if err = create(tempPath); err != nil {
		return err
	}

	return os.Rename(tempPath, target)
}
