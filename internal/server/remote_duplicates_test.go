package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"contiwatch/internal/config"
	"contiwatch/internal/dockerwatcher"
)

func TestRemoteEndpointNormalizesOnlyConfiguredAddress(t *testing.T) {
	remotes := []config.RemoteServer{
		{Name: "primary", URL: "HTTPS://Agent.EXAMPLE:443/agent/"},
		{Name: "duplicate", URL: "https://agent.example/agent"},
		{Name: "other port", URL: "https://agent.example:8443/agent"},
		{Name: "other scheme", URL: "http://agent.example/agent"},
		{Name: "other path", URL: "https://agent.example/other"},
	}
	duplicates := remoteServerDuplicates(remotes)
	if len(duplicates) != 1 || duplicates["duplicate"] != "primary" {
		t.Fatalf("unexpected duplicate entries: %v", duplicates)
	}
}

func TestRemoteServerSaveRejectsDuplicateEndpoint(t *testing.T) {
	store, err := config.NewStore(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	previous := config.RemoteServer{Name: "primary", URL: "https://agent.example", Maintenance: true}
	if _, err := store.Update(func(cfg *config.Config) {
		cfg.RemoteServers = []config.RemoteServer{previous, {Name: "other", URL: "https://agent.example:8443", Maintenance: true}}
	}); err != nil {
		t.Fatal(err)
	}
	s := &Server{store: store}
	for _, body := range []string{
		`{"name":"new","url":"HTTPS://Agent.EXAMPLE:443/"}`,
		`{"name":"other","original_name":"other","url":"https://agent.example/"}`,
	} {
		response := httptest.NewRecorder()
		s.handleServers(response, httptest.NewRequest(http.MethodPost, "/api/servers", strings.NewReader(body)))
		if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "primary") {
			t.Fatalf("expected duplicate validation and primary name: %d %s", response.Code, response.Body)
		}
	}
	if got := store.Get().RemoteServers; len(got) != 2 || got[1].URL != "https://agent.example:8443" {
		t.Fatal("duplicate save modified the configured servers")
	}
}

func TestRemoteScanSkipsExistingDuplicateEndpoint(t *testing.T) {
	var scans atomic.Int32
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/config" && r.Method == http.MethodGet:
			writeJSON(w, http.StatusOK, config.DefaultConfig())
		case r.URL.Path == "/api/scan" && r.Method == http.MethodPost:
			scans.Add(1)
			writeJSON(w, http.StatusOK, dockerwatcher.ScanResult{})
		default:
			t.Errorf("unexpected agent request: %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer agent.Close()
	store, err := config.NewStore(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := store.Update(func(cfg *config.Config) {
		cfg.RemoteServers = []config.RemoteServer{{Name: "primary", URL: agent.URL}, {Name: "duplicate", URL: agent.URL + "/"}}
	})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{
		store: store, scanStates: make(map[string]scanState),
		serverInfo: map[string]serverInfoSnapshot{
			"remote:primary": {Status: "online"}, "remote:duplicate": {Status: "online"},
		},
	}

	s.triggerRemoteScans(context.Background(), cfg.RemoteServers)
	if scans.Load() != 1 {
		t.Fatalf("want exactly one scan, got %d", scans.Load())
	}
	if status := s.scanStates["remote:duplicate"].State; status != scanStateIdle {
		t.Fatalf("unexpected scan state for skipped duplicate: %q", status)
	}
	response := httptest.NewRecorder()
	s.handleScan(response, httptest.NewRequest(http.MethodPost, "/api/scan?server=remote:duplicate", nil))
	if response.Code != http.StatusConflict || scans.Load() != 1 {
		t.Fatalf("duplicate targeted scan was not rejected: %d %s", response.Code, response.Body)
	}

	// Maintenance on the primary entry applies to this endpoint.
	cfg.RemoteServers = append([]config.RemoteServer(nil), cfg.RemoteServers...)
	cfg.RemoteServers[0].Maintenance = true
	s.triggerRemoteScans(context.Background(), cfg.RemoteServers)
	if scans.Load() != 1 {
		t.Fatal("a duplicate must not bypass maintenance on the primary")
	}
	servers := sanitizeRemoteServersForResponse(cfg.RemoteServers)
	if servers[0].DuplicateOf != "" || servers[1].DuplicateOf != "primary" {
		t.Fatal("incorrect duplicate markers")
	}
}
