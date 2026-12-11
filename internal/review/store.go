package review

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// Store keeps one review as review.json in a directory. The viewer's
// extension reads the same file, so every write replaces it whole.
type Store struct {
	Dir string
}

func (s Store) path() string { return filepath.Join(s.Dir, "review.json") }

// Exists reports whether a review has been saved here.
func (s Store) Exists() bool {
	_, err := os.Stat(s.path())
	return err == nil
}

// Load reads the saved review.
func (s Store) Load() (*Review, error) {
	data, err := os.ReadFile(s.path())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no review in %s", s.Dir)
	}
	if err != nil {
		return nil, fmt.Errorf("reading the review: %w", err)
	}
	var r Review
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("reading %s: %w", s.path(), err)
	}
	return &r, nil
}

// Create saves a new review, replacing any saved one.
func (s Store) Create(r *Review) error {
	return s.locked(func() error { return s.save(r) })
}

// Update loads the review, applies change and saves it. The agent, the
// viewer's key bindings and the person's shell all write here, so the whole
// read-change-write holds a file lock.
func (s Store) Update(change func(*Review) error) (*Review, error) {
	var r *Review
	err := s.locked(func() error {
		var err error
		if r, err = s.Load(); err != nil {
			return err
		}
		if err := change(r); err != nil {
			return err
		}
		return s.save(r)
	})
	return r, err
}

func (s Store) locked(do func() error) error {
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", s.Dir, err)
	}
	lock, err := os.OpenFile(filepath.Join(s.Dir, "review.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("locking the review: %w", err)
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("locking the review: %w", err)
	}
	return do()
}

func (s Store) save(r *Review) error {
	if r.Steps == nil {
		r.Steps = []Step{}
	}
	if r.Comments == nil {
		r.Comments = []Comment{}
	}
	if r.Concerns == nil {
		r.Concerns = []Concern{}
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding the review: %w", err)
	}
	tmp := s.path() + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("saving the review: %w", err)
	}
	if err := os.Rename(tmp, s.path()); err != nil {
		return fmt.Errorf("saving the review: %w", err)
	}
	return nil
}
