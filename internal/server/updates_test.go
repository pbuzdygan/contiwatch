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

	history, err := openOperationHistory(filepath.Join(t.TempDir(), "update_history.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{scanStates: map[string]scanState{}, updateOperationHistory: history}
	result := dockerwatcher.ScanResult{
		ServerName: "remote",
		Containers: []dockerwatcher.ContainerStatus{
			{ID: "agent-id", Name: "contiwatch-agent-dev", Image: "eccc16ed2d1a", Policy: config.PolicyUpdate, UpdateAvailable: true},
			{ID: "app-id", Name: "app", Image: "app:latest", Policy: config.PolicyUpdate, UpdateAvailable: true},
		},
	}

	ctx := context.WithValue(t.Context(), scheduledUpdateContextKey{}, true)
	updated, err := s.autoUpdateRemote(ctx, config.DefaultConfig(), config.RemoteServer{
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
	entries := history.list()
	if len(entries) != 2 || entries[0].Trigger != "scheduled" || entries[0].Status != stackJobSucceeded ||
		entries[0].ContainerID != "agent-id" || entries[0].ReplacementID != "agent-new-id" {
		t.Fatalf("want confirmed scheduled agent replacement in history, got %+v", entries)
	}
	result.ServerName = "remote"
	scans := []dockerwatcher.ScanResult{result, {ServerName: "another-server", Containers: result.Containers}}
	s.addUpdateHistoryLinks(scans)
	if scans[0].Containers[1].UpdateHistoryID != entries[0].ID || scans[1].Containers[1].UpdateHistoryID != "" ||
		result.Containers[1].UpdateHistoryID != "" {
		t.Fatal("only the matching server and replacement should link to the update")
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
	historyPath := filepath.Join(t.TempDir(), "update_history.json")
	history, err := openOperationHistory(historyPath)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{store: store, updateOperationHistory: history}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/update/app-id?server=remote:test", nil)
	s.handleUpdateContainer(recorder, request)
	if recorder.Code != http.StatusBadGateway || !strings.Contains(recorder.Body.String(), "update result unconfirmed") {
		t.Fatalf("want unconfirmed outcome, got %d: %s", recorder.Code, recorder.Body.String())
	}
	reopened, err := openOperationHistory(historyPath)
	if err != nil {
		t.Fatal(err)
	}
	s.updateOperationHistory = reopened
	s.handleLogs(httptest.NewRecorder(), httptest.NewRequest(http.MethodDelete, "/api/logs", nil))
	recorder = httptest.NewRecorder()
	s.handleLogs(recorder, httptest.NewRequest(http.MethodGet, "/api/logs?kind=update-history", nil))
	var entries []operationHistoryEntry
	if err := json.Unmarshal(recorder.Body.Bytes(), &entries); err != nil || recorder.Code != http.StatusOK ||
		len(entries) != 1 || entries[0].Trigger != "manual" || entries[0].ContainerID != "app-id" ||
		entries[0].Status != stackJobUnconfirmed || entries[0].FinishedAt == nil {
		t.Fatalf("want durable unconfirmed manual update, got %d: %s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "EOF") {
		t.Fatal("update history must not contain raw agent errors")
	}
}

func TestManualAgentUpdateHistoryWaitsForReplacement(t *testing.T) {
	old := dockerwatcher.ContainerStatus{ID: "old-agent", Name: "agent", Updated: true}
	replacement := dockerwatcher.ContainerStatus{ID: "new-agent", Name: old.Name, Updated: true}
	statusRequested := make(chan struct{}, 1)
	verify := make(chan struct{}, 1)
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/self-update":
			w.WriteHeader(http.StatusAccepted)
		case "/api/status":
			select {
			case statusRequested <- struct{}{}:
			default:
			}
			<-verify
			writeJSON(w, http.StatusOK, dockerwatcher.ScanResult{
				Containers: []dockerwatcher.ContainerStatus{old, replacement},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer agent.Close()
	defer close(verify)
	store, err := config.NewStore(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Update(func(cfg *config.Config) {
		cfg.RemoteServers = []config.RemoteServer{{Name: "test", URL: agent.URL}}
	}); err != nil {
		t.Fatal(err)
	}
	history, err := openOperationHistory(filepath.Join(t.TempDir(), "update_history.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{
		store: store, updateOperationHistory: history,
		lastScans: []dockerwatcher.ScanResult{{ServerName: "test", Containers: []dockerwatcher.ContainerStatus{old}}},
	}
	response := httptest.NewRecorder()
	s.handleUpdateContainer(response, httptest.NewRequest(http.MethodPost,
		"/api/update/old-agent?server=remote:test&self_update=1", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "agent restarting") {
		t.Fatalf("want immediate restart response, got %d: %s", response.Code, response.Body.String())
	}
	select {
	case <-statusRequested:
	case <-time.After(5 * time.Second):
		t.Fatal("controller did not check the agent restart")
	}
	running := history.list()
	if len(running) != 1 || running[0].Status != stackJobRunning {
		t.Fatalf("want the history entry to remain running until confirmation, got %+v", running)
	}
	verify <- struct{}{}
	waitUntil(t, func() bool {
		entries := history.list()
		return len(entries) == 1 && entries[0].Status == stackJobSucceeded && entries[0].ReplacementID == replacement.ID
	})
}
