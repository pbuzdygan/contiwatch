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
	operationHistoryRetention = 30 * 24 * time.Hour
	operationHistoryLimit     = 1000
	operationHistoryNameLimit = 128
)

type operationHistoryEntry struct {
	ID            string         `json:"id"`
	Scope         string         `json:"scope"`
	Name          string         `json:"name"`
	Action        string         `json:"action,omitempty"`
	Trigger       string         `json:"trigger,omitempty"`
	ContainerID   string         `json:"container_id,omitempty"`
	ReplacementID string         `json:"replacement_id,omitempty"`
	Stage         string         `json:"stage,omitempty"`
	Status        stackJobStatus `json:"status"`
	StartedAt     time.Time      `json:"started_at"`
	FinishedAt    *time.Time     `json:"finished_at,omitempty"`
}

type operationHistory struct {
	path    string
	mu      sync.Mutex
	entries []operationHistoryEntry
	timer   *time.Timer
	dirty   bool
}

func openOperationHistory(path string) (*operationHistory, error) {
	history := &operationHistory{path: path}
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
		return nil, errors.New("invalid operation history")
	}
	now := time.Now()
	slices.SortFunc(history.entries, func(a, b operationHistoryEntry) int {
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

func (h *operationHistory) put(entry operationHistoryEntry, now time.Time) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !entry.StartedAt.After(now.Add(-operationHistoryRetention)) {
		return h.maintainLocked(now)
	}
	h.entries = slices.DeleteFunc(h.entries, func(old operationHistoryEntry) bool {
		if old.ID != entry.ID {
			return false
		}
		if entry.Stage == "" {
			entry.Stage = old.Stage
		}
		return true
	})
	h.entries = append(h.entries, entry)
	slices.SortStableFunc(h.entries, func(a, b operationHistoryEntry) int {
		return b.StartedAt.Compare(a.StartedAt)
	})
	h.dirty = true
	return h.maintainLocked(now)
}

func (h *operationHistory) list() []operationHistoryEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	_ = h.maintainLocked(time.Now())
	return append([]operationHistoryEntry{}, h.entries...)
}

func (h *operationHistory) maintainLocked(now time.Time) error {
	previous := len(h.entries)
	h.entries = slices.DeleteFunc(h.entries, func(entry operationHistoryEntry) bool {
		return !entry.StartedAt.After(now.Add(-operationHistoryRetention))
	})
	if len(h.entries) > operationHistoryLimit {
		clear(h.entries[operationHistoryLimit:])
		h.entries = h.entries[:operationHistoryLimit]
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

func (h *operationHistory) scheduleLocked(now time.Time) {
	if h.timer != nil {
		h.timer.Stop()
		h.timer = nil
	}
	var next time.Time
	if len(h.entries) > 0 {
		next = h.entries[len(h.entries)-1].StartedAt.Add(operationHistoryRetention)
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

func boundedOperationName(name string) string {
	if len(name) > operationHistoryNameLimit {
		return strings.ToValidUTF8(name[:operationHistoryNameLimit], "")
	}
	return name
}

func (s *Server) observeStackOperation(job *stackJob) {
	if s.stackOperationHistory == nil {
		return
	}
	job.mu.Lock()
	entry := operationHistoryEntry{
		ID: job.id, Name: boundedOperationName(job.name), Scope: boundedOperationName(job.scope),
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
