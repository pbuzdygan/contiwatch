package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"contiwatch/internal/config"
	"contiwatch/internal/dockerwatcher"
)

func TestAgentSelfUpdateAndComposeAreMutuallyExclusive(t *testing.T) {
	var helperStarts, checks, removed atomic.Int32
	var helperExited, failStart atomic.Bool
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/_ping":
			w.Header().Set("API-Version", "1.43")
		case r.Method == http.MethodGet && r.URL.Path == "/v1.43/containers/agent-id/json":
			writeJSON(w, http.StatusOK, map[string]any{"Config": map[string]string{"Image": "test:agent"}})
		case r.Method == http.MethodPost && r.URL.Path == "/v1.43/images/create":
			writeJSON(w, http.StatusOK, map[string]string{"status": "pulled"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1.43/containers/create":
			writeJSON(w, http.StatusCreated, map[string]string{"Id": "helper-id"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1.43/containers/helper-id/start":
			helperStarts.Add(1)
			if failStart.Load() {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "start response unavailable"})
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/v1.43/containers/helper-id/logs":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/v1.43/containers/helper-id/json":
			if checks.Add(1) == 1 {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "daemon unavailable"})
				return
			}
			status := "running"
			if helperExited.Load() {
				status = "exited"
			}
			if failStart.Load() {
				status = "created"
			}
			writeJSON(w, http.StatusOK, map[string]any{"State": map[string]string{"Status": status}})
		case r.Method == http.MethodDelete && r.URL.Path == "/v1.43/containers/helper-id":
			if r.URL.Query().Get("force") == "1" || r.URL.Query().Get("force") == "true" {
				t.Error("must not forcibly remove the helper after an unconfirmed start")
			}
			removed.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected Docker request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer daemon.Close()
	watcher, err := dockerwatcher.NewWithHost("tcp://" + strings.TrimPrefix(daemon.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()
	store, err := config.NewStore(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{agentMode: true, watcher: watcher, store: store, stackJobs: newStackJobManager()}

	release, err := s.agentCompose.reserveCompose()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.scheduleAgentSelfUpdate(t.Context(), "agent-id"); !errors.Is(err, errAgentComposeBusy) {
		t.Fatalf("want self-update deferred during Compose, got %v", err)
	}
	if helperStarts.Load() != 0 {
		t.Fatal("self-update helper started during Compose")
	}
	release()
	if err := s.scheduleAgentSelfUpdate(t.Context(), "agent-id"); err != nil {
		t.Fatal(err)
	}
	defer helperExited.Store(true)
	waitUntil(t, func() bool { return checks.Load() > 0 })

	for _, test := range []struct {
		path string
		run  http.HandlerFunc
	}{
		{"/api/stacks/action", s.handleStackAction},
		{"/api/stacks/jobs", s.handleStackJobs},
		{stackJobSubmissionPath, s.handleStackJobSubmission},
	} {
		body := `{"name":"test","action":"up","compose_yaml":"services: {}", "submission_id":"0123456789abcdef0123456789abcdef", "agent_instance":"` + s.stackJobs.instance + `"}`
		response := httptest.NewRecorder()
		test.run(response, httptest.NewRequest(http.MethodPost, test.path, strings.NewReader(body)))
		if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), errAgentSelfUpdating.Error()) {
			t.Fatalf("%s: want update conflict, got %d %s", test.path, response.Code, response.Body)
		}
	}
	helperExited.Store(true)
	composeAvailable := func() bool {
		release, err := s.agentCompose.reserveCompose()
		if err != nil {
			return false
		}
		release()
		return true
	}
	waitUntil(t, composeAvailable)

	failStart.Store(true)
	if err := s.scheduleAgentSelfUpdate(t.Context(), "agent-id"); err == nil {
		t.Fatal("expected the helper start error to reach the caller")
	}
	waitUntil(t, composeAvailable)
	if removed.Load() != 1 {
		t.Fatal("expected the unstarted helper to be removed before the gate reopened")
	}
}

func TestAgentComposeGateResolvesConcurrentAdmission(t *testing.T) {
	var gate agentComposeGate
	var winners atomic.Int32
	start := make(chan struct{})
	admitted := make(chan struct{}, 2)
	finish := make(chan struct{})
	for _, reserve := range []func() (func(), error){gate.reserveCompose, gate.reserveUpdate} {
		go func() {
			<-start
			release, err := reserve()
			if err == nil {
				winners.Add(1)
			}
			admitted <- struct{}{}
			if err == nil {
				<-finish
				release()
			}
		}()
	}
	close(start)
	defer close(finish)
	for range 2 {
		<-admitted
	}
	if winners.Load() != 1 {
		t.Fatalf("want exactly one winner, got %d", winners.Load())
	}
}

func TestAgentComposeReservationLivesUntilJobExits(t *testing.T) {
	var gate agentComposeGate
	m := newStackJobManager()
	done := make(chan struct{})
	_, err := m.start(stackJobSpec{key: "app", timeout: time.Minute, reserve: gate.reserveCompose}, func(context.Context, *stackJob) error {
		<-done
		return errors.New("fixture Compose failure")
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gate.reserveUpdate(); !errors.Is(err, errAgentComposeBusy) {
		t.Fatalf("want busy gate before job completion, got %v", err)
	}
	close(done)
	waitUntil(t, func() bool {
		release, err := gate.reserveUpdate()
		if err != nil {
			return false
		}
		release()
		return true
	})
}
