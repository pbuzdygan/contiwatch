package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"contiwatch/internal/config"
	"contiwatch/internal/dockerwatcher"
	"contiwatch/internal/notify"
)

func TestBuildScanSummarySeparatesDetectedUpdatedAndRemaining(t *testing.T) {
	s := &Server{}
	result := dockerwatcher.ScanResult{Containers: []dockerwatcher.ContainerStatus{
		{Name: "updated", Updated: true, Policy: config.PolicyUpdate},
		{Name: "skipped", UpdateAvailable: true, Policy: config.PolicyUpdate, Error: "skipped: policy"},
		{Name: "failed", UpdateAvailable: true, Policy: config.PolicyUpdate, Error: "update failed: pull error"},
	}}

	summary := s.buildScanSummary(result)

	if summary.detected != 3 || summary.updated != 1 || summary.remaining != 2 {
		t.Fatalf("unexpected update counts: %+v", summary)
	}
	if summary.skipped != 1 || summary.failed != 1 || summary.ready != 0 {
		t.Fatalf("unexpected outcome counts: %+v", summary)
	}
}

func TestAutoUpdateLocalRecordsContainerFailure(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "docker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	daemon := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/_ping":
			w.Header().Set("API-Version", "1.43")
		case r.Method == http.MethodGet && r.URL.Path == "/v1.43/containers/app-id/json":
			writeJSON(w, http.StatusOK, map[string]any{
				"Id": "app-id", "Name": "/app", "Image": "old-image",
				"Config": map[string]string{"Image": "app:latest"},
				"State":  map[string]bool{"Running": true},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1.43/images/create":
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "registry unavailable"})
		default:
			t.Errorf("unexpected Docker request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})}
	done := make(chan error, 1)
	go func() { done <- daemon.Serve(listener) }()
	defer func() {
		if err := daemon.Close(); err != nil {
			t.Error(err)
		}
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("serve fake Docker API: %v", err)
		}
	}()

	s := &Server{scanStates: map[string]scanState{}}
	result := dockerwatcher.ScanResult{Containers: []dockerwatcher.ContainerStatus{
		{ID: "app-id", Name: "app", Policy: config.PolicyUpdate, UpdateAvailable: true},
	}}
	local := config.LocalServer{Name: "test", Socket: socket}
	got, count, err := s.autoUpdateLocal(t.Context(), config.DefaultConfig(), local, result)
	if err != nil || count != 0 {
		t.Fatalf("want batch result with no applied updates, got count %d and %v", count, err)
	}
	container := got.Containers[0]
	if container.Updated || !container.UpdateAvailable || !strings.HasPrefix(container.Error, "update failed:") || !strings.Contains(container.Error, "registry unavailable") {
		t.Fatalf("unexpected container result: %+v", container)
	}
	if summary := s.buildScanSummary(got); summary.failed != 1 || summary.ready != 0 {
		t.Fatalf("unexpected scan summary: %+v", summary)
	}
}

func TestRemoteAgentUpdateTargetSupportsLegacyAgentWithoutMisclassifyingOtherContainers(t *testing.T) {
	tests := []struct {
		name      string
		container dockerwatcher.ContainerStatus
		expected  bool
	}{
		{name: "explicit self marker", container: dockerwatcher.ContainerStatus{Self: true}, expected: true},
		{name: "legacy agent with tagged image", container: dockerwatcher.ContainerStatus{Name: "contiwatch-agent-dev", Image: "ghcr.io/pbuzdygan/contiwatch:dev_latest"}, expected: true},
		{name: "legacy agent with image ID", container: dockerwatcher.ContainerStatus{Name: "contiwatch-agent-dev", Image: "eccc16ed2d1a"}, expected: true},
		{name: "other contiwatch service", container: dockerwatcher.ContainerStatus{Name: "contiwatch-dashboard", Image: "ghcr.io/pbuzdygan/contiwatch:dev_latest"}, expected: false},
		{name: "unrelated agent", container: dockerwatcher.ContainerStatus{Name: "metrics-agent", Image: "example/metrics:latest"}, expected: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isRemoteAgentUpdateTarget(test.container); got != test.expected {
				t.Fatalf("expected %t, got %t", test.expected, got)
			}
		})
	}
}

func TestAutoUpdateRemoteUpdatesAgentLastAndConfirmsRestart(t *testing.T) {
	requestOrder := []string{}
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/self-update":
			id := r.URL.Query().Get("container")
			requestOrder = append(requestOrder, "self:"+id)
			writeJSON(w, http.StatusOK, map[string]string{"status": "scheduled"})
		case strings.HasPrefix(r.URL.Path, "/api/update/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/update/")
			requestOrder = append(requestOrder, id)
			writeJSON(w, http.StatusOK, dockerwatcher.UpdateResult{ID: id, Name: "app", Updated: true})
		case r.URL.Path == "/api/status":
			writeJSON(w, http.StatusOK, dockerwatcher.ScanResult{
				CheckedAt: time.Now(),
				Containers: []dockerwatcher.ContainerStatus{
					{ID: "app-new-id", Name: "app", Updated: true},
					{ID: "agent-new-id", Name: "contiwatch-agent-dev", Self: true, Updated: true},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer agent.Close()

	s := &Server{scanStates: map[string]scanState{}}
	result := dockerwatcher.ScanResult{
		ServerName: "remote",
		Containers: []dockerwatcher.ContainerStatus{
			{ID: "agent-id", Name: "contiwatch-agent-dev", Image: "eccc16ed2d1a", Policy: config.PolicyUpdate, UpdateAvailable: true},
			{ID: "app-id", Name: "app", Image: "app:latest", Policy: config.PolicyUpdate, UpdateAvailable: true},
		},
	}

	updated, err := s.autoUpdateRemote(context.Background(), config.DefaultConfig(), config.RemoteServer{
		Name: "remote", URL: agent.URL,
	}, &result)
	if err != nil {
		t.Fatalf("auto update remote: %v", err)
	}
	if updated != 2 {
		t.Fatalf("expected two confirmed updates, got %d", updated)
	}
	if len(requestOrder) != 2 || requestOrder[0] != "app-id" || requestOrder[1] != "self:agent-id" {
		t.Fatalf("unexpected update order: %v", requestOrder)
	}
	if len(result.Containers) != 2 || !result.Containers[0].Updated || !result.Containers[1].Updated {
		t.Fatalf("expected refreshed confirmed status, got %+v", result.Containers)
	}
}

func TestHandleSelfUpdateRejectsNonAgentContainer(t *testing.T) {
	s := &Server{agentMode: true}
	req := httptest.NewRequest(http.MethodPost, "/api/self-update?container=not-the-running-agent", nil)
	recorder := httptest.NewRecorder()

	s.handleSelfUpdate(recorder, req)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d", http.StatusBadRequest, recorder.Code)
	}
}

func TestUpdateFailureNotifications(t *testing.T) {
	messages := make(chan string, 2)
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Embeds []struct{ Description string }
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload.Embeds) != 1 {
			t.Errorf("unexpected webhook payload: %v", err)
		} else {
			messages <- payload.Embeds[0].Description
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer webhook.Close()

	enabled := true
	cfg := config.DefaultConfig()
	cfg.DiscordWebhookURL = webhook.URL
	cfg.DiscordNotificationsEnabled = &enabled
	cfg.DiscordNotifyOnContainerUpdated = &enabled
	scan := dockerwatcher.ScanResult{ServerName: "test", Local: true, Containers: []dockerwatcher.ContainerStatus{
		{ID: "container-id", Name: "app", Error: "update failed: pull update image: sensitive-fixture"},
	}}
	s := &Server{discord: notify.NewDiscordClient(webhook.URL), lastScans: []dockerwatcher.ScanResult{scan}}
	s.sendScanNotification(cfg, scan)
	s.reportManualUpdateFailure(cfg, "test", "local", "container-id", errors.New("start: sensitive-fixture"))

	for _, reason := range []string{"Image download failed", "Docker could not start"} {
		select {
		case message := <-messages:
			if !strings.Contains(message, reason) || !strings.Contains(message, "app") || !strings.Contains(message, "test (local)") || strings.Contains(message, "sensitive-fixture") {
				t.Errorf("unexpected notification %q", message)
			}
		default:
			t.Fatalf("no notification for %q", reason)
		}
	}
}

func TestManualRemoteUpdateWithMissingResultIsUnconfirmed(t *testing.T) {
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer agent.Close()

	store, err := config.NewStore(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Update(func(cfg *config.Config) {
		cfg.RemoteServers = []config.RemoteServer{{Name: "test", URL: agent.URL}}
	}); err != nil {
		t.Fatal(err)
	}
	s := &Server{store: store}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/update/app-id?server=remote:test", nil)
	s.handleUpdateContainer(recorder, request)
	if recorder.Code != http.StatusBadGateway || !strings.Contains(recorder.Body.String(), "update result unconfirmed") {
		t.Fatalf("want unconfirmed outcome, got %d: %s", recorder.Code, recorder.Body.String())
	}
}
