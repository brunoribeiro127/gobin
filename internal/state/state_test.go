package state_test

import (
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/brunoribeiro127/gobin/internal/state"
)

func TestStore(t *testing.T) {
	t.Parallel()

	t.Run("add-and-read", func(t *testing.T) {
		t.Parallel()

		path := filepath.Join(t.TempDir(), "state.json")
		store := state.NewStore(path)

		dirs, err := store.BinDirs()
		require.NoError(t, err)
		assert.Empty(t, dirs)

		dir1, dir2 := t.TempDir(), t.TempDir()
		require.NoError(t, store.AddBinDir(dir1))
		require.NoError(t, store.AddBinDir(dir2))
		require.NoError(t, store.AddBinDir(dir1))

		dirs, err = state.NewStore(path).BinDirs()
		require.NoError(t, err)
		assert.Equal(t, []string{dir1, dir2}, dirs)
	})

	t.Run("concurrent", func(t *testing.T) {
		t.Parallel()

		path := filepath.Join(t.TempDir(), "state.json")
		base := t.TempDir()

		const count = 20
		expected := make([]string, count)

		var group sync.WaitGroup
		for i := range count {
			expected[i] = filepath.Join(base, strconv.Itoa(i))
			group.Go(func() {
				other := state.NewStore(path)
				unlock, err := other.Lock()
				if assert.NoError(t, err) {
					defer unlock()
					assert.NoError(t, other.AddBinDir(expected[i]))
				}
			})
		}
		group.Wait()

		dirs, err := state.NewStore(path).BinDirs()
		require.NoError(t, err)
		assert.ElementsMatch(t, expected, dirs)
	})

	t.Run("unwritable", func(t *testing.T) {
		t.Parallel()

		store := state.NewStore(filepath.Join(t.TempDir(), "missing", "state.json"))
		require.ErrorContains(t, store.AddBinDir(t.TempDir()), "writing state file")
	})

	t.Run("unreadable", func(t *testing.T) {
		t.Parallel()

		for name, content := range map[string]string{
			"empty":               "",
			"invalid":             "not json",
			"unsupported-version": `{"version":2,"binDirs":[]}`,
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				path := filepath.Join(t.TempDir(), "state.json")
				require.NoError(t, os.WriteFile(path, []byte(content), 0600))
				store := state.NewStore(path)

				_, err := store.BinDirs()
				require.ErrorContains(t, err, path)

				require.ErrorContains(t, store.AddBinDir(t.TempDir()), path)

				actual, err := os.ReadFile(path)
				require.NoError(t, err)
				assert.Equal(t, content, string(actual))
			})
		}
	})
}
