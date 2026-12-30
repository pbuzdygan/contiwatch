package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"contiwatch/internal/config"
)

func TestServerRenameKeepsStackStorageAndRemoteToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	store, err := config.NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Update(func(cfg *config.Config) {
		cfg.LocalServers = []config.LocalServer{{Name: "desktop", Socket: "/fixture.sock"}}
		cfg.RemoteServers = []config.RemoteServer{{Name: "nas", URL: "http://agent.invalid", Token: "synthetic-token", Maintenance: true}}
	}); err != nil {
		t.Fatal(err)
	}
	s := &Server{store: store}
	for _, request := range []struct {
		path, body string
		handler    http.HandlerFunc
	}{
		{"/api/locals", `{"original_name":"desktop","name":"Local Docker","socket":"/fixture.sock"}`, s.handleLocals},
		{"/api/servers", `{"original_name":"nas","name":"Remote NAS","url":"http://agent.invalid","maintenance":true}`, s.handleServers},
	} {
		response := httptest.NewRecorder()
		request.handler(response, httptest.NewRequest(http.MethodPost, request.path, strings.NewReader(request.body)))
		if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "synthetic-token") {
			t.Fatalf("rename at %s returned %d or exposed its token", request.path, response.Code)
		}
	}
	reopened, err := config.NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg := reopened.Get()
	if len(cfg.LocalServers) != 1 || cfg.LocalServers[0].Name != "Local Docker" ||
		len(cfg.RemoteServers) != 1 || cfg.RemoteServers[0].Name != "Remote NAS" ||
		cfg.RemoteServers[0].Token != "synthetic-token" {
		t.Fatal("rename must replace each server and preserve its agent token")
	}
	for name, want := range map[string]string{"Local Docker": "desktop", "Remote NAS": "nas"} {
		key, err := resolveStackStorageKey(cfg, name)
		if err != nil || key != want {
			t.Fatalf("storage for %q = %q, want %q (%v)", name, key, want, err)
		}
	}
	if _, err := resolveStackStorageKey(cfg, "nas"); !errors.Is(err, errStackStorageClaimed) {
		t.Fatalf("a stale pre-rename scope must not access the renamed server's files: %v", err)
	}
	keys, err := serverStackStorageChange(cfg, "", "nas", func(string) ([]stackSummary, error) {
		t.Fatal("reusing a claimed name must allocate separate storage")
		return nil, nil
	})
	if err != nil || keys["nas"] == "" || keys["nas"] == "nas" {
		t.Fatalf("reused name did not get separate storage: %v", err)
	}
}

func TestOfflineStackJobIsRejectedBeforeSubmission(t *testing.T) {
	s := &Server{serverInfo: map[string]serverInfoSnapshot{
		serverInfoKey("remote", "nas"): {Status: "offline"},
	}}
	for _, handler := range []http.HandlerFunc{s.handleStackJobs, s.handleStackAction} {
		req := httptest.NewRequest(http.MethodPost, "/api/stacks/jobs", strings.NewReader(
			`{"scope":"remote:nas","name":"media","action":"up"}`,
		))
		response := httptest.NewRecorder()
		handler(response, req)
		if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), errStackTargetOffline.Error()) {
			t.Fatalf("offline action was not rejected before submission: %d %s", response.Code, response.Body)
		}
	}
}
