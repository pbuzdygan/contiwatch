package dockerwatcher

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDockerClientNegotiatesSupportedEngineAPIs(t *testing.T) {
	for _, version := range []string{"1.40", "1.43", "1.55"} {
		t.Run(version, func(t *testing.T) {
			testDockerClientNegotiation(t, version)
		})
	}
}

func testDockerClientNegotiation(t *testing.T, version string) {
	listed := false
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			w.Header().Set("API-Version", version)
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.URL.Path != "/v"+version+"/containers/json" {
			t.Errorf("unexpected daemon request %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		listed = true
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
	}))
	defer daemon.Close()
	watcher, err := NewWithHost(daemon.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()
	containers, err := watcher.Containers(context.Background())
	if err != nil || !listed || len(containers) != 0 {
		t.Fatalf("host API negotiation failed: %v", err)
	}
}

func TestDockerClientRejectsAPI139(t *testing.T) {
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_ping" {
			t.Errorf("unexpected daemon request %s", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("API-Version", "1.39")
	}))
	defer daemon.Close()
	watcher, err := NewWithHost(daemon.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()
	if _, err := watcher.Containers(t.Context()); err == nil || !strings.Contains(err.Error(), "minimum supported API version is 1.40") {
		t.Fatalf("want minimum API error, got %v", err)
	}
}

func TestDockerClientRejectsAPI139Override(t *testing.T) {
	t.Setenv("DOCKER_API_VERSION", "1.39")
	watcher, err := New()
	if watcher != nil {
		watcher.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "minimum Docker API version is 1.40") {
		t.Fatalf("want minimum API error for override, got %v", err)
	}
}

func TestDockerClientDistinguishesUnavailableDaemon(t *testing.T) {
	daemon := httptest.NewServer(http.NotFoundHandler())
	daemon.Close()
	watcher, err := NewWithHost(daemon.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()
	if _, err := watcher.Containers(t.Context()); err == nil || strings.Contains(err.Error(), "minimum supported API version") {
		t.Fatalf("want a connection error, got %v", err)
	}
}
