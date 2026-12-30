package server

import (
	"context"
	"encoding/json"
	"errors"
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

func TestRemoteStackSubmissionRetriesLostAcknowledgement(t *testing.T) {
	useFastStackJobPolling(t)
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	t.Setenv("STACK_SUBMISSION_TEST_CALLS", calls)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\nprintf 'docker\\n' >> \"$STACK_SUBMISSION_TEST_CALLS\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	agent := &Server{agentMode: true, agentToken: "test-token", store: store, mux: http.NewServeMux(), stackJobs: newStackJobManager()}
	agent.mux.HandleFunc(stackJobSubmissionPath, agent.handleStackJobSubmission)
	agent.mux.HandleFunc("/api/stacks/jobs", agent.handleStackJobs)

	var posts atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == stackJobSubmissionPath && posts.Add(1) == 1 {
			// The agent accepted the real request. Drop the acknowledgement before the controller receives it.
			accepted := httptest.NewRecorder()
			agent.ServeHTTP(accepted, r)
			if accepted.Code != http.StatusAccepted {
				t.Errorf("agent did not accept original submission: %d", accepted.Code)
			}
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Errorf("drop test connection: %v", err)
				return
			}
			_ = conn.Close()
			return
		}
		agent.ServeHTTP(w, r)
	}))
	defer upstream.Close()

	remote := config.RemoteServer{URL: upstream.URL, Token: "test-token"}
	id := strings.Repeat("c", 32)
	job := &stackJob{id: id}
	request := stackActionRequest{Name: "test", Action: "up", ComposeYml: "services: {}"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := (&Server{}).runRemoteStackJob(ctx, job, remote, request); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(calls)
	if err != nil || string(data) != "docker\n" || posts.Load() != 2 {
		t.Fatalf("want two submissions and exactly one Docker invocation, got %d, %q, %v", posts.Load(), data, err)
	}

	request.SubmissionID, request.AgentInstance = id, agent.stackJobs.instance
	request.ComposeYml += "\n# different input"
	if _, err := sendRemoteStackSubmission(ctx, remote, request); err == nil || !strings.Contains(err.Error(), "409") {
		t.Fatalf("want conflict when reusing an ID with different inputs, got %v", err)
	}
	request.AgentInstance = strings.Repeat("0", 32)
	if _, err := sendRemoteStackSubmission(ctx, remote, request); !errors.Is(err, errStackJobUnconfirmed) {
		t.Fatalf("want unconfirmed when the agent instance changes, got %v", err)
	}
	data, err = os.ReadFile(calls)
	if err != nil || string(data) != "docker\n" {
		t.Fatalf("rejected submissions must not run Docker: %q, %v", data, err)
	}
}

func TestRemoteStackSubmissionDoesNotReplayAgainstLegacyAgent(t *testing.T) {
	var posts atomic.Int32
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == stackJobSubmissionPath && r.Method == http.MethodGet:
			w.WriteHeader(http.StatusNotFound)
		case r.URL.Path == "/api/stacks/jobs" && r.Method == http.MethodPost:
			posts.Add(1)
			var request stackActionRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.SubmissionID != "" || request.AgentInstance != "" {
				t.Errorf("legacy submission changed: %v", err)
			}
			w.WriteHeader(http.StatusBadGateway)
		default:
			t.Errorf("unexpected legacy request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer agent.Close()
	job := &stackJob{id: strings.Repeat("d", 32)}
	err := (&Server{}).runRemoteStackJob(context.Background(), job, config.RemoteServer{URL: agent.URL},
		stackActionRequest{Name: "test", Action: "up", ComposeYml: "services: {}"})
	if !errors.Is(err, errStackJobUnconfirmed) || posts.Load() != 1 {
		t.Fatalf("want one legacy submission and unconfirmed outcome, got %d and %v", posts.Load(), err)
	}
}
