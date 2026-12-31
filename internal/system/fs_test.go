package system_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/brunoribeiro127/gobin/internal/system"
)

func TestFileSystem_CreateDir(t *testing.T) {
	t.Parallel()

	fs := system.NewFileSystem()

	tempDir := t.TempDir()

	err := fs.CreateDir(filepath.Join(tempDir, "test"), 0700)
	require.NoError(t, err)

	stat, err := os.Stat(filepath.Join(tempDir, "test"))
	require.NoError(t, err)
	assert.True(t, stat.IsDir())
}

func TestFileSystem_CreateTempDir(t *testing.T) {
	t.Parallel()

	fs := system.NewFileSystem()

	tempDir := t.TempDir()

	tempDir, cleanup, err := fs.CreateTempDir(tempDir, "test")
	require.NoError(t, err)

	stat, err := os.Stat(tempDir)
	require.NoError(t, err)
	assert.True(t, stat.IsDir())

	err = cleanup()
	require.NoError(t, err)

	_, err = os.Stat(tempDir)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestFileSystem_IsInDir(t *testing.T) {
	t.Parallel()

	fs := system.NewFileSystem()

	tempDir := t.TempDir()
	dir := filepath.Join(tempDir, "bin")
	similarDir := filepath.Join(tempDir, "bin2")
	inside := filepath.Join(dir, "file")
	outside := filepath.Join(similarDir, "file")
	for _, path := range []string{inside, outside} {
		require.NoError(t, os.Mkdir(filepath.Dir(path), 0700))
		require.NoError(t, os.WriteFile(path, nil, 0700))
	}

	link := filepath.Join(similarDir, "link")
	require.NoError(t, os.Symlink(inside, link))
	linkToLink := filepath.Join(tempDir, "link")
	require.NoError(t, os.Symlink(link, linkToLink))
	linkOutside := filepath.Join(dir, "link")
	require.NoError(t, os.Symlink(outside, linkOutside))
	linkedDir := filepath.Join(tempDir, "linked-bin")
	require.NoError(t, os.Symlink(dir, linkedDir))

	missing := filepath.Join(tempDir, "missing")

	cases := map[string]struct {
		path        string
		dir         string
		expected    bool
		expectedErr error
	}{
		"success-file":                 {path: inside, dir: dir, expected: true},
		"success-link":                 {path: link, dir: dir, expected: true},
		"success-link-to-link":         {path: linkToLink, dir: dir, expected: true},
		"success-file-in-linked-dir":   {path: filepath.Join(linkedDir, "file"), dir: dir, expected: true},
		"success-linked-dir":           {path: inside, dir: linkedDir, expected: true},
		"success-file-in-similar-dir":  {path: outside, dir: dir},
		"success-link-to-outside-file": {path: linkOutside, dir: dir},
		"success-same-dir":             {path: dir, dir: dir},
		"success-parent-dir":           {path: tempDir, dir: dir},
		"error-missing-path":           {path: missing, dir: dir, expectedErr: os.ErrNotExist},
		"error-missing-dir":            {path: inside, dir: missing, expectedErr: os.ErrNotExist},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			actual, err := fs.IsInDir(tc.path, tc.dir)
			require.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expected, actual)
		})
	}
}

func TestFileSystem_ListBinaries(t *testing.T) {
	t.Parallel()

	fs := system.NewFileSystem()

	tempDir := t.TempDir()

	err := os.Mkdir(filepath.Join(tempDir, "dir"), 0700)
	require.NoError(t, err)

	if runtime.GOOS == "windows" {
		err = os.WriteFile(filepath.Join(tempDir, "bin.exe"), []byte{'M', 'Z'}, 0755)
		require.NoError(t, err)

		err = os.WriteFile(filepath.Join(tempDir, "file"), []byte{}, 0644)
		require.NoError(t, err)
	} else {
		err = os.WriteFile(filepath.Join(tempDir, "bin"), []byte{}, 0755)
		require.NoError(t, err)

		err = os.WriteFile(filepath.Join(tempDir, "file"), []byte{}, 0644)
		require.NoError(t, err)
	}

	binaries, err := fs.ListBinaries(tempDir)
	require.NoError(t, err)
	if runtime.GOOS == "windows" {
		assert.Equal(t, []string{filepath.Join(tempDir, "bin.exe")}, binaries)
	} else {
		assert.Equal(t, []string{filepath.Join(tempDir, "bin")}, binaries)
	}

	binaries, err = fs.ListBinaries(filepath.Join(tempDir, "missing"))
	require.NoError(t, err)
	assert.Empty(t, binaries)

	_, err = fs.ListBinaries("invalid\x00path")
	require.Error(t, err)
}

func TestFileSystem_LocateBinaryInPath(t *testing.T) {
	fs := system.NewFileSystem()

	tempDir := t.TempDir()

	if runtime.GOOS == "windows" {
		err := os.WriteFile(filepath.Join(tempDir, "bin.exe"), []byte{'M', 'Z'}, 0755)
		require.NoError(t, err)
	} else {
		err := os.WriteFile(filepath.Join(tempDir, "bin"), []byte{}, 0755)
		require.NoError(t, err)
	}

	t.Setenv("PATH", tempDir)

	if runtime.GOOS == "windows" {
		binaries := fs.LocateBinaryInPath("bin.exe")
		assert.Equal(t, []string{filepath.Join(tempDir, "bin.exe")}, binaries)
	} else {
		binaries := fs.LocateBinaryInPath("bin")
		assert.Equal(t, []string{filepath.Join(tempDir, "bin")}, binaries)
	}
}

func TestFileSystem_Move(t *testing.T) {
	t.Parallel()

	fs := system.NewFileSystem()

	tempDir := t.TempDir()

	err := os.Mkdir(filepath.Join(tempDir, "dir1"), 0700)
	require.NoError(t, err)

	err = os.WriteFile(filepath.Join(tempDir, "dir1", "bin"), []byte{}, 0755)
	require.NoError(t, err)

	err = os.Mkdir(filepath.Join(tempDir, "dir2"), 0700)
	require.NoError(t, err)

	err = fs.Move(filepath.Join(tempDir, "dir1", "bin"), filepath.Join(tempDir, "dir2", "bin"))
	require.NoError(t, err)

	_, err = os.Stat(filepath.Join(tempDir, "dir1", "bin"))
	require.ErrorIs(t, err, os.ErrNotExist)

	stat, err := os.Stat(filepath.Join(tempDir, "dir2", "bin"))
	require.NoError(t, err)
	assert.True(t, stat.Mode().IsRegular())
}

func TestFileSystem_MoveWithSymlink(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		fs := system.NewFileSystem()

		source := filepath.Join(t.TempDir(), "bin")
		target := filepath.Join(t.TempDir(), "bin@v1")
		require.NoError(t, os.WriteFile(source, []byte("content"), 0700))

		require.NoError(t, fs.MoveWithSymlink(source, target))

		link, err := os.Readlink(source)
		require.NoError(t, err)
		assert.Equal(t, target, link)

		info, err := os.Lstat(target)
		require.NoError(t, err)
		assert.True(t, info.Mode().IsRegular())
		if runtime.GOOS != "windows" {
			assert.Equal(t, os.FileMode(0700), info.Mode().Perm())
		}

		content, err := os.ReadFile(target)
		require.NoError(t, err)
		assert.Equal(t, "content", string(content))

		assertFiles(t, filepath.Dir(source), "bin")
		assertFiles(t, filepath.Dir(target), "bin@v1")
	})

	t.Run("error-keeps-source", func(t *testing.T) {
		t.Parallel()

		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("directory permissions have no effect")
		}

		fs := system.NewFileSystem()

		sourceDir, targetDir := t.TempDir(), t.TempDir()
		source := filepath.Join(sourceDir, "bin")
		require.NoError(t, os.WriteFile(source, []byte("content"), 0700))

		// The copy works, but the original cannot be replaced by a link.
		require.NoError(t, os.Chmod(sourceDir, 0500))
		t.Cleanup(func() { _ = os.Chmod(sourceDir, 0700) })
		require.ErrorIs(t, fs.MoveWithSymlink(source, filepath.Join(targetDir, "bin")), os.ErrPermission)

		// The copy fails.
		require.ErrorIs(t, fs.MoveWithSymlink(source, filepath.Join(targetDir, "missing", "bin")), os.ErrNotExist)

		info, err := os.Lstat(source)
		require.NoError(t, err)
		assert.True(t, info.Mode().IsRegular())
		assertFiles(t, targetDir)
	})
}

func TestFileSystem_Remove(t *testing.T) {
	t.Parallel()

	fs := system.NewFileSystem()

	tempDir := t.TempDir()

	err := os.Mkdir(filepath.Join(tempDir, "dir"), 0700)
	require.NoError(t, err)

	err = os.WriteFile(filepath.Join(tempDir, "dir", "bin"), []byte{}, 0755)
	require.NoError(t, err)

	err = fs.Remove(filepath.Join(tempDir, "dir", "bin"))
	require.NoError(t, err)

	_, err = os.Stat(filepath.Join(tempDir, "dir", "bin"))
	require.ErrorIs(t, err, os.ErrNotExist)

	err = fs.Remove(filepath.Join(tempDir, "dir"))
	require.NoError(t, err)

	_, err = os.Stat(filepath.Join(tempDir, "dir"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestFileSystem_ReplaceSymlink(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		fs := system.NewFileSystem()

		sourceDir := t.TempDir()
		dir := filepath.Join(t.TempDir(), "go", "bin")
		link := filepath.Join(dir, "bin")

		for _, name := range []string{"bin1", "bin2"} {
			source := filepath.Join(sourceDir, name)
			require.NoError(t, os.WriteFile(source, nil, 0700))
			require.NoError(t, fs.ReplaceSymlink(source, link))

			target, err := os.Readlink(link)
			require.NoError(t, err)
			assert.Equal(t, source, target)
			assertFiles(t, dir, "bin")
		}
	})

	t.Run("error-keeps-target", func(t *testing.T) {
		t.Parallel()

		fs := system.NewFileSystem()

		dir := t.TempDir()
		target := filepath.Join(dir, "bin")
		require.NoError(t, os.MkdirAll(filepath.Join(target, "content"), 0700))

		require.Error(t, fs.ReplaceSymlink(filepath.Join(dir, "source"), target))

		assertFiles(t, target, "content")
		assertFiles(t, dir, "bin")
	})
}

func TestFileSystem_ResolvePath(t *testing.T) {
	t.Parallel()

	fs := system.NewFileSystem()

	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	file, link := filepath.Join(dir, "file"), filepath.Join(dir, "link")
	require.NoError(t, os.WriteFile(file, nil, 0600))
	require.NoError(t, os.Symlink(file, link))

	cases := map[string]struct {
		path        string
		expected    string
		expectedErr error
	}{
		"success-file":  {path: file, expected: file},
		"success-link":  {path: link, expected: file},
		"error-missing": {path: filepath.Join(dir, "missing"), expectedErr: os.ErrNotExist},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			actual, resolveErr := fs.ResolvePath(tc.path)
			require.ErrorIs(t, resolveErr, tc.expectedErr)
			assert.Equal(t, tc.expected, actual)
		})
	}
}

func TestFileSystem_FileSize(t *testing.T) {
	t.Parallel()

	fs := system.NewFileSystem()
	path := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(path, []byte("12345"), 0o600))
	require.NoError(t, os.Symlink(path, path+"-link"))

	size, err := fs.FileSize(path + "-link")
	require.NoError(t, err)
	assert.Equal(t, int64(5), size)

	_, err = fs.FileSize(path + "-missing")
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestFileSystem_SymlinkTarget(t *testing.T) {
	t.Parallel()

	fs := system.NewFileSystem()

	tempDir := t.TempDir()

	err := os.WriteFile(filepath.Join(tempDir, "bin1"), []byte{}, 0755)
	require.NoError(t, err)

	err = os.Symlink(filepath.Join(tempDir, "bin1"), filepath.Join(tempDir, "bin"))
	require.NoError(t, err)

	target, err := fs.SymlinkTarget(filepath.Join(tempDir, "bin"))
	require.NoError(t, err)
	require.Equal(t, filepath.Join(tempDir, "bin1"), target)
}

// assertFiles checks the names of all files in a directory.
func assertFiles(t *testing.T, dir string, expected ...string) {
	t.Helper()

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)

	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	assert.Equal(t, expected, names)
}
