package dockerwatcher

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"contiwatch/internal/config"
)

func TestUpdateContainerVerifiesReplacement(t *testing.T) {
	tests := []struct {
		name        string
		running     bool
		replacement string
		wantError   string
	}{
		{name: "running", running: true, replacement: `{"Image":"new-image","State":{"Status":"running","Running":true}}`},
		{name: "stopped", replacement: `{"Image":"new-image","State":{"Status":"created"}}`},
		{name: "inspect fails", running: true, wantError: "verify updated container"},
		{name: "image absent", running: true, replacement: `{"State":{"Status":"running","Running":true}}`, wantError: "applied image ID is unavailable"},
		{name: "state absent", running: true, replacement: `{"Image":"new-image"}`, wantError: "runtime state is unavailable"},
		{name: "exited after starting", running: true, replacement: `{"Image":"new-image","State":{"Status":"exited","ExitCode":1}}`, wantError: `unexpected runtime state "exited"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path := strings.TrimPrefix(r.URL.Path, "/v1.43")
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + path {
				case "HEAD /_ping", "GET /_ping":
					w.Header().Set("API-Version", "1.43")
				case "GET /containers/old/json":
					state := `{"Status":"exited"}`
					if tt.running {
						state = `{"Status":"running","Running":true}`
					}
					_, _ = w.Write([]byte(`{"Id":"old","Name":"/app","Image":"old-image","Config":{"Image":"app:latest"},"HostConfig":{},"State":` + state + `}`))
				case "POST /images/create":
					_, _ = w.Write([]byte("{\"status\":\"pulled\"}\n"))
				case "GET /images/app:latest/json":
					_, _ = w.Write([]byte(`{"Id":"new-image"}`))
				case "POST /containers/old/stop", "POST /containers/new/start":
					if !tt.running {
						t.Errorf("unexpected stop or start for stopped target: %s", path)
					}
					w.WriteHeader(http.StatusNoContent)
				case "DELETE /containers/old":
					w.WriteHeader(http.StatusNoContent)
				case "POST /containers/create":
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{"Id":"new"}`))
				case "GET /containers/new/json":
					if tt.replacement == "" {
						http.Error(w, `{"message":"inspect unavailable"}`, http.StatusServiceUnavailable)
						return
					}
					_, _ = w.Write([]byte(tt.replacement))
				default:
					t.Errorf("unexpected Docker request %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer daemon.Close()
			watcher, err := NewWithHost(daemon.URL)
			if err != nil {
				t.Fatal(err)
			}
			defer watcher.Close()

			cfg := config.DefaultConfig()
			cfg.UpdateStoppedContainers = true
			cfg.PruneDanglingImages = tt.wantError != ""
			result, err := watcher.UpdateContainer(t.Context(), "old", cfg)
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) || result.Updated {
					t.Fatalf("want unverified update with error %q, got %+v and %v", tt.wantError, result, err)
				}
				return
			}
			wantState := "stopped"
			if tt.running {
				wantState = "online"
			}
			if err != nil || !result.Updated || result.ID != "new" || result.AppliedImageID != "new-image" || result.CurrentState != wantState {
				t.Fatalf("want verified update in state %s, got %+v and %v", wantState, result, err)
			}
		})
	}
}
