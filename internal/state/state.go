// Package state stores what gobin needs to remember between runs.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/gofrs/flock"
)

// currentVersion is the version of the state file format.
const currentVersion = 1

// state is the content of the state file.
type state struct {
	Version int `json:"version"`
	// BinDirs lists the Go binary directories that gobin created links in.
	BinDirs []string `json:"binDirs"`
}

// Store reads and writes the state file.
type Store struct {
	path string
}

// NewStore creates a new store for the state file with the given path. The file
// is created when there is something to store.
func NewStore(path string) *Store {
	return &Store{path: path}
}

// BinDirs returns the Go binary directories that gobin created links in. It
// returns an error if the state file exists but cannot be read.
func (s *Store) BinDirs() ([]string, error) {
	current, err := s.read()
	if err != nil {
		return nil, err
	}

	return current.BinDirs, nil
}

// Lock waits until no other goroutine or process holds the lock, and returns a
// function to release it. It must be held while managed binaries, links or the
// state file change.
func (s *Store) Lock() (func(), error) {
	// Each call opens the file again, so it also blocks other goroutines.
	lock := flock.New(filepath.Join(filepath.Dir(s.path), "lock"))
	if err := lock.Lock(); err != nil {
		return nil, fmt.Errorf("locking %s: %w", lock.Path(), err)
	}

	return func() { _ = lock.Unlock() }, nil
}

// AddBinDir stores a Go binary directory, if not stored yet. The caller must
// hold the lock.
func (s *Store) AddBinDir(dir string) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}

	current, err := s.read()
	if err != nil || slices.Contains(current.BinDirs, dir) {
		return err
	}

	current.BinDirs = append(current.BinDirs, dir)

	return s.write(current)
}

// read reads the state file. A missing file is an empty state.
func (s *Store) read() (state, error) {
	content, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return state{Version: currentVersion}, nil
	} else if err != nil {
		return state{}, fmt.Errorf("reading state file: %w", err)
	}

	var current state
	if err = json.Unmarshal(content, &current); err != nil {
		return state{}, fmt.Errorf("reading state file %s: %w", s.path, err)
	}

	if current.Version != currentVersion {
		return state{}, fmt.Errorf("reading state file %s: unsupported version %d", s.path, current.Version)
	}

	return current, nil
}

// write replaces the state file in a single step, so that it is never left
// incomplete.
func (s *Store) write(current state) error {
	content, err := json.MarshalIndent(current, "", "  ")
	if err != nil {
		return err
	}

	temp, err := os.CreateTemp(filepath.Dir(s.path), filepath.Base(s.path)+".*")
	if err != nil {
		return fmt.Errorf("writing state file: %w", err)
	}
	defer func() { _ = os.Remove(temp.Name()) }()

	_, writeErr := temp.Write(append(content, '\n'))
	if err = errors.Join(writeErr, temp.Sync(), temp.Close()); err != nil {
		return fmt.Errorf("writing state file: %w", err)
	}

	if err = os.Rename(temp.Name(), s.path); err != nil {
		return fmt.Errorf("writing state file: %w", err)
	}

	return nil
}
