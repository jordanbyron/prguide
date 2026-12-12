package review

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// RefusalsFile is the JSONL log of agent command refusals in a review folder.
const RefusalsFile = "refusals.jsonl"

// Refusal is one command prguide refused an agent.
type Refusal struct {
	At      time.Time `json:"at"`
	Phase   Phase     `json:"phase,omitempty"`
	Command string    `json:"command"`
	Role    string    `json:"role,omitempty"`
	Harness string    `json:"harness,omitempty"`
	Error   string    `json:"error"`
}

func (s Store) refusalsPath() string { return filepath.Join(s.Dir, RefusalsFile) }

// RecordRefusal appends rec to refusals.jsonl in the review folder. It does
// not create s.Dir, so calling it before a review exists fails cleanly.
func (s Store) RecordRefusal(rec Refusal) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(rec); err != nil {
		return fmt.Errorf("encoding refusal: %w", err)
	}
	f, err := os.OpenFile(s.refusalsPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("opening refusals log: %w", err)
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("locking refusals log: %w", err)
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		return fmt.Errorf("writing refusal: %w", err)
	}
	return nil
}

// Refusals returns every refusal recorded for this review. A missing log
// returns nil with no error, and malformed lines are skipped.
func (s Store) Refusals() ([]Refusal, error) {
	f, err := os.Open(s.refusalsPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading refusals log: %w", err)
	}
	defer func() { _ = f.Close() }()

	var out []Refusal
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var rec Refusal
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue
		}
		out = append(out, rec)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("scanning refusals log: %w", err)
	}
	return out, nil
}
