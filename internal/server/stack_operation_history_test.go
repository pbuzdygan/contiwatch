package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStackOperationHistoryTracksJobWithoutSavingRawError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stack_history.json")
	history, err := openStackOperationHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{stackOperationHistory: history}
	started := make(chan struct{})
	finish := make(chan struct{})
	job, err := newStackJobManager().start(stackJobSpec{
		name: "media", scope: "remote:nas", action: "redeploy", timeout: time.Minute, observe: s.observeStackOperation,
	}, func(_ context.Context, job *stackJob) error {
		job.setStage("pull")
		close(started)
		<-finish
		return errors.New("synthetic-secret-value")
	})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	running := history.list()
	close(finish)
	if len(running) != 1 || running[0].Status != stackJobRunning || running[0].Stage != "pull" {
		t.Fatalf("want running operation with last stage, got %+v", running)
	}
	waitUntil(t, func() bool {
		entries := history.list()
		return len(entries) == 1 && entries[0].Status == stackJobFailed
	})

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "synthetic-secret-value") {
		t.Fatal("operation history contains raw process output")
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("history must use private file permissions: %v", err)
	}

	reopened, err := openStackOperationHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	s = &Server{stackOperationHistory: reopened}
	s.addLog("info", "ordinary event")
	s.handleLogs(httptest.NewRecorder(), httptest.NewRequest(http.MethodDelete, "/api/logs", nil))

	rr := httptest.NewRecorder()
	s.handleLogs(rr, httptest.NewRequest(http.MethodGet, "/api/logs?kind=stack-history", nil))
	var entries []stackOperationEntry
	if err := json.Unmarshal(rr.Body.Bytes(), &entries); err != nil || rr.Code != http.StatusOK ||
		len(entries) != 1 || entries[0].ID != job.id || entries[0].Status != stackJobFailed ||
		entries[0].Stage != "pull" || entries[0].FinishedAt == nil {
		t.Fatalf("want completed record after restart and clearing ordinary events, got %d %+v", rr.Code, entries)
	}
}

func TestStackOperationHistoryExpiresAndCapsRecords(t *testing.T) {
	now := time.Now()
	path := filepath.Join(t.TempDir(), "stack_history.json")
	entries := []stackOperationEntry{
		{ID: "expired", StartedAt: now.Add(-stackOperationRetention - time.Minute), Status: stackJobSucceeded},
		{ID: "interrupted", StartedAt: now.Add(-time.Hour), Status: stackJobRunning, Stage: "up"},
	}
	for i := 0; i < stackOperationLimit; i++ {
		entries = append(entries, stackOperationEntry{
			ID: fmt.Sprintf("job-%d", i), Status: stackJobSucceeded,
			StartedAt: now.Add(-time.Hour - time.Duration(i+1)*time.Second),
		})
	}
	data, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	history, err := openStackOperationHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	got := history.list()
	if len(got) != stackOperationLimit || got[0].ID != "interrupted" ||
		got[0].Status != stackJobUnconfirmed || got[0].Stage != "up" {
		t.Fatal("expected capped history and an unconfirmed interrupted operation")
	}
	got[0].Status = stackJobSucceeded
	if err := history.put(got[0], now); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "expired") {
		t.Fatalf("expired records must also be removed from disk: %v", err)
	}
	if updated := history.list(); len(updated) != stackOperationLimit || updated[0].Status != stackJobSucceeded {
		t.Fatal("recovered result must replace its original record")
	}
}
