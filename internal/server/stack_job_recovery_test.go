package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"contiwatch/internal/config"
)

func TestRemoteStackJobRecoveryAfterControllerRestart(t *testing.T) {
	useFastStackJobPolling(t)
	var posts, reads atomic.Int32
	token := "fixture-token"
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == stackJobSubmissionPath {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/stacks/jobs" {
			posts.Add(1)
			writeJSON(w, http.StatusAccepted, stackJobView{ID: "agent-job", Status: "running"})
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/api/stacks/jobs" || r.URL.Query().Get("id") != "agent-job" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if reads.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, http.StatusOK, stackJobView{ID: "agent-job", Status: "succeeded"})
	}))
	defer agent.Close()

	dir := t.TempDir()
	first := &Server{stackJobStateDir: dir}
	remote := config.RemoteServer{Name: "test-agent", URL: agent.URL, Token: token}
	id := strings.Repeat("a", 32)
	job := &stackJob{id: id, startedAt: time.Now(), status: stackJobRunning}
	payload := parsedStackActionRequest{
		stackActionRequest: stackActionRequest{Name: "test-stack", Action: "pull", ComposeYml: "private-compose", Env: "PRIVATE=env"},
		serverName:         remote.Name, remote: remote,
	}
	job.remoteIDKnown = func(id string) {
		first.rememberRemoteStackJob(job, payload, id)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	accepted := job.remoteIDKnown
	job.remoteIDKnown = func(id string) {
		accepted(id)
		cancel()
	}
	if err := first.runRemoteStackJob(ctx, job, remote, payload.stackActionRequest); err == nil {
		t.Fatal("expected interruption after the agent accepted the job")
	}
	file := filepath.Join(dir, id+".json")
	saved, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{token, remote.URL, payload.Env, payload.ComposeYml} {
		if strings.Contains(string(saved), secret) {
			t.Fatal("recovery record contains private agent or stack data")
		}
	}

	renamed := remote
	renamed.Name = "renamed-agent"
	cfg := config.Config{
		RemoteServers:    []config.RemoteServer{renamed},
		StackStorageKeys: map[string]string{renamed.Name: remote.Name},
	}
	restarted := &Server{stackJobStateDir: dir, stackJobs: newStackJobManager()}
	restarted.restoreRemoteStackJobs(cfg)
	waitUntil(t, func() bool {
		restored, ok := restarted.stackJobs.get(id)
		return ok && restored.view(time.Now()).Status == "succeeded"
	})
	if posts.Load() != 1 || reads.Load() != 2 {
		t.Fatalf("want one submission and two recovery reads, got %d and %d", posts.Load(), reads.Load())
	}

	afterCompletion := &Server{stackJobStateDir: dir, stackJobs: newStackJobManager()}
	afterCompletion.restoreRemoteStackJobs(cfg)
	response := httptest.NewRecorder()
	afterCompletion.handleStackJobStatus(response, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/stacks/jobs?id=%s", id), nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"status":"succeeded"`) ||
		!strings.Contains(response.Body.String(), `"scope":"remote:renamed-agent"`) {
		t.Fatalf("completed job unavailable after restart: %d %s", response.Code, response.Body)
	}
}

func TestRemoteStackRecoveryDoesNotQueryChangedTarget(t *testing.T) {
	s := &Server{stackJobStateDir: t.TempDir(), stackJobs: newStackJobManager()}
	id := strings.Repeat("b", 32)
	record := remoteStackJobRecord{ID: id, AgentID: "agent-job", Name: "stack", Server: "host",
		Action: "up", StartedAt: time.Now(), Status: stackJobRunning}
	if err := s.writeRemoteStackRecord(record); err != nil {
		t.Fatal(err)
	}
	s.restoreRemoteStackJobs(config.Config{RemoteServers: []config.RemoteServer{{Name: "host", URL: "http://changed.invalid"}}})
	job, ok := s.stackJobs.get(id)
	if !ok || job.view(time.Now()).Status != "unconfirmed" {
		t.Fatal("expected an unconfirmed result for a different agent URL")
	}
}

func TestRemoteStackJobReconcilesAfterTimeout(t *testing.T) {
	useFastStackJobPolling(t)
	for _, status := range []int{http.StatusOK, http.StatusNotFound} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Query().Get("id") != "existing-job" {
					t.Errorf("unexpected recovery request %s %s", r.Method, r.URL)
				}
				if status == http.StatusNotFound {
					w.WriteHeader(status)
					return
				}
				writeJSON(w, status, stackJobView{ID: "existing-job", Status: "succeeded"})
			}))
			defer agent.Close()
			ctx, cancel := context.WithCancelCause(context.Background())
			cancel(errStackActionTimedOut)
			err := resumeRemoteStackJob(ctx, &stackJob{}, config.RemoteServer{URL: agent.URL}, "existing-job", "")
			if status == http.StatusOK && err != nil {
				t.Fatalf("want recovered success, got %v", err)
			}
			if status == http.StatusNotFound && !errors.Is(err, errStackJobUnconfirmed) {
				t.Fatalf("want unconfirmed after agent lost the job, got %v", err)
			}
		})
	}
}
