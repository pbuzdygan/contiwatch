package server

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	stackOperationRetention = 30 * 24 * time.Hour
	stackOperationLimit     = 1000
	stackOperationNameLimit = 128
)

type stackOperationEntry struct {
	ID         string         `json:"id"`
	Scope      string         `json:"scope"`
	Name       string         `json:"name"`
	Action     string         `json:"action"`
	Stage      string         `json:"stage,omitempty"`
	Status     stackJobStatus `json:"status"`
	StartedAt  time.Time      `json:"started_at"`
	FinishedAt *time.Time     `json:"finished_at,omitempty"`
}

type stackOperationHistory struct {
	path    string
	mu      sync.Mutex
	entries []stackOperationEntry
	timer   *time.Timer
	dirty   bool
}

func openStackOperationHistory(path string) (*stackOperationHistory, error) {
	history := &stackOperationHistory{path: path}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	data, err := readPrivateStackFile(root, filepath.Base(path), stackFileLimit)
	if errors.Is(err, fs.ErrNotExist) {
		return history, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &history.entries); err != nil {
		return nil, errors.New("invalid stack operation history")
	}
	now := time.Now()
	slices.SortFunc(history.entries, func(a, b stackOperationEntry) int {
		return b.StartedAt.Compare(a.StartedAt)
	})
	for i := range history.entries {
		entry := &history.entries[i]
		if entry.Status == stackJobRunning {
			// A recovered remote job can replace this result using the same ID.
			entry.Status = stackJobUnconfirmed
			entry.FinishedAt = &now
			history.dirty = true
		}
	}
	// The in-memory view can still be used if the disk is temporarily read-only.
	_ = history.maintainLocked(now)
	return history, nil
}

func (h *stackOperationHistory) put(entry stackOperationEntry, now time.Time) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !entry.StartedAt.After(now.Add(-stackOperationRetention)) {
		return h.maintainLocked(now)
	}
	h.entries = slices.DeleteFunc(h.entries, func(old stackOperationEntry) bool {
		if old.ID != entry.ID {
			return false
		}
		if entry.Stage == "" {
			entry.Stage = old.Stage
		}
		return true
	})
	h.entries = append(h.entries, entry)
	slices.SortStableFunc(h.entries, func(a, b stackOperationEntry) int {
		return b.StartedAt.Compare(a.StartedAt)
	})
	h.dirty = true
	return h.maintainLocked(now)
}

func (h *stackOperationHistory) list() []stackOperationEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	_ = h.maintainLocked(time.Now())
	return append([]stackOperationEntry{}, h.entries...)
}

func (h *stackOperationHistory) maintainLocked(now time.Time) error {
	previous := len(h.entries)
	h.entries = slices.DeleteFunc(h.entries, func(entry stackOperationEntry) bool {
		return !entry.StartedAt.After(now.Add(-stackOperationRetention))
	})
	if len(h.entries) > stackOperationLimit {
		clear(h.entries[stackOperationLimit:])
		h.entries = h.entries[:stackOperationLimit]
	}
	h.dirty = h.dirty || len(h.entries) != previous
	var err error
	if h.dirty {
		data, marshalErr := json.Marshal(h.entries)
		if marshalErr != nil {
			err = marshalErr
		} else {
			err = writePrivateFileAtomically(h.path, data)
		}
		h.dirty = err != nil
	}
	h.scheduleLocked(now)
	return err
}

func (h *stackOperationHistory) scheduleLocked(now time.Time) {
	if h.timer != nil {
		h.timer.Stop()
		h.timer = nil
	}
	var next time.Time
	if len(h.entries) > 0 {
		next = h.entries[len(h.entries)-1].StartedAt.Add(stackOperationRetention)
	}
	if retry := now.Add(time.Minute); h.dirty && (next.IsZero() || retry.Before(next)) {
		next = retry
	}
	if !next.IsZero() {
		h.timer = time.AfterFunc(next.Sub(now), func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			_ = h.maintainLocked(time.Now())
		})
	}
}

func boundedStackOperationName(name string) string {
	if len(name) > stackOperationNameLimit {
		return strings.ToValidUTF8(name[:stackOperationNameLimit], "")
	}
	return name
}

func (s *Server) observeStackOperation(job *stackJob) {
	if s.stackOperationHistory == nil {
		return
	}
	job.mu.Lock()
	entry := stackOperationEntry{
		ID: job.id, Name: boundedStackOperationName(job.name), Scope: boundedStackOperationName(job.scope),
		Action: job.action, StartedAt: job.startedAt, Status: job.status,
	}
	if isValidStackAction(job.stage) {
		entry.Stage = job.stage
	}
	if !job.finishedAt.IsZero() {
		finished := job.finishedAt
		entry.FinishedAt = &finished
	}
	job.mu.Unlock()
	if err := s.stackOperationHistory.put(entry, time.Now()); err != nil {
		s.addLog("warn", "Unable to persist stack operation history")
	}
}
