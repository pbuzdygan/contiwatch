package server

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"time"
)

const (
	stackSaveJournalFile = ".contiwatch-save-rollback.json"
	stackSaveTempFile    = ".contiwatch-save.tmp"
	// Snapshot bytes use base64 in JSON. Allow space for the metadata and padding.
	stackSaveJournalLimit = 4*((2*stackFileLimit+stackHistoryLimit+2)/3) + 4096
)

var errInvalidStackSaveJournal = errors.New("invalid stack save recovery record")

// A nil snapshot means this file was not part of the save. An absent snapshot
// means the file must be removed during rollback.
type stackSaveSnapshot struct {
	Present  bool      `json:"present"`
	Data     []byte    `json:"data,omitempty"`
	Modified time.Time `json:"modified"`
}

type stackSaveJournal struct {
	Version int                `json:"version"`
	Compose *stackSaveSnapshot `json:"compose,omitempty"`
	Env     *stackSaveSnapshot `json:"env,omitempty"`
	History *stackSaveSnapshot `json:"history,omitempty"`
}

func captureStackSaveSnapshot(root *os.Root, name string, limit int64) (*stackSaveSnapshot, error) {
	data, err := readPrivateStackFile(root, name, limit)
	if errors.Is(err, fs.ErrNotExist) {
		return &stackSaveSnapshot{}, nil
	}
	if err != nil {
		return nil, err
	}
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	return &stackSaveSnapshot{Present: true, Data: data, Modified: info.ModTime()}, nil
}

func beginStackSave(root *os.Root, composeChanged, envChanged, historyChanged bool) error {
	journal := stackSaveJournal{Version: 1}
	for _, file := range []struct {
		name    string
		limit   int64
		changed bool
		before  **stackSaveSnapshot
	}{
		{"docker-compose.yml", stackFileLimit, composeChanged, &journal.Compose},
		{".env", stackFileLimit, envChanged, &journal.Env},
		{stackHistoryFile, stackHistoryLimit, historyChanged, &journal.History},
	} {
		if file.changed {
			snapshot, err := captureStackSaveSnapshot(root, file.name, file.limit)
			if err != nil {
				return err
			}
			*file.before = snapshot
		}
	}
	data, err := json.Marshal(journal)
	if err != nil {
		return err
	}
	if len(data) > stackSaveJournalLimit {
		return errInvalidStackSaveJournal
	}
	if err := replacePrivateStackFileWithTemp(root, stackSaveJournalFile, stackSaveTempFile, data); err != nil {
		return err
	}
	return syncStackSaveDirectory(root)
}

func recoverStackSave(root *os.Root) error {
	// This scratch file can contain stack data. Its name is reserved for
	// saves and recovery, both of which hold the stack editor lock.
	if _, err := root.Lstat(stackSaveTempFile); err == nil {
		if err := root.Remove(stackSaveTempFile); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	data, err := readPrivateStackFile(root, stackSaveJournalFile, stackSaveJournalLimit)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var journal stackSaveJournal
	if err := json.Unmarshal(data, &journal); err != nil || journal.Version != 1 ||
		(journal.Compose == nil && journal.Env == nil && journal.History == nil) {
		return errInvalidStackSaveJournal
	}

	files := []struct {
		name   string
		limit  int
		before *stackSaveSnapshot
	}{
		{"docker-compose.yml", stackFileLimit, journal.Compose},
		{".env", stackFileLimit, journal.Env},
		{stackHistoryFile, stackHistoryLimit, journal.History},
	}
	for _, file := range files {
		if file.before != nil && (len(file.before.Data) > file.limit ||
			(!file.before.Present && len(file.before.Data) != 0)) {
			return errInvalidStackSaveJournal
		}
	}
	for _, file := range files {
		if file.before == nil {
			continue
		}
		if err := writeStackSaveFile(root, file.name, file.before.Data, file.before.Present); err != nil {
			return err
		}
		if file.before.Present && !file.before.Modified.IsZero() {
			if err := root.Chtimes(file.name, file.before.Modified, file.before.Modified); err != nil {
				return err
			}
		}
	}
	return finishStackSave(root)
}

func writeStackSaveFile(root *os.Root, name string, data []byte, present bool) error {
	if present {
		return replacePrivateStackFileWithTemp(root, name, stackSaveTempFile, data)
	}
	if err := root.Remove(name); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Keep the rollback record until all file replacements and removals are durable.
func finishStackSave(root *os.Root) error {
	if err := syncStackSaveDirectory(root); err != nil {
		return err
	}
	if err := root.Remove(stackSaveJournalFile); err != nil {
		return err
	}
	return syncStackSaveDirectory(root)
}

func syncStackSaveDirectory(root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
