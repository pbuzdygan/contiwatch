package dockerwatcher

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDockerHealthSummarizesLegacyDiskUsage(t *testing.T) {
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/_ping":
			w.Header().Set("API-Version", "1.43")
		case "/v1.43/info", "/v1.43/version":
			_, _ = w.Write([]byte(`{}`))
		case "/v1.43/containers/json":
			_, _ = w.Write([]byte(`[]`))
		case "/v1.43/system/df":
			_, _ = w.Write([]byte(`{
				"LayersSize": 1000,
				"Images": [{"Containers":1,"Size":700,"SharedSize":100},{"Containers":0,"Size":500,"SharedSize":100}],
				"Containers": [{"State":"running","SizeRw":100},{"State":"exited","SizeRw":200}],
				"Volumes": [{"UsageData":{"RefCount":1,"Size":300}},{"UsageData":{"RefCount":0,"Size":400}}],
				"BuildCache": [{"InUse":true,"Size":500},{"InUse":false,"Size":600}]
			}`))
		default:
			t.Errorf("unexpected daemon request %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer daemon.Close()
	watcher, err := NewWithHost(daemon.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()
	snapshot, err := watcher.DockerHealth(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if snapshot.Images.SizeBytes != 1000 || snapshot.Images.ReclaimableBytes != 400 || snapshot.Images.Active != 1 {
		t.Fatalf("unexpected images summary: %#v", snapshot.Images)
	}
	if snapshot.Containers.SizeBytes != 300 || snapshot.Containers.ReclaimableBytes != 200 || snapshot.Containers.Active != 1 {
		t.Fatalf("unexpected containers summary: %#v", snapshot.Containers)
	}
	if snapshot.Volumes.SizeBytes != 700 || snapshot.Volumes.ReclaimableBytes != 400 || snapshot.Volumes.Active != 1 {
		t.Fatalf("unexpected volumes summary: %#v", snapshot.Volumes)
	}
	if snapshot.BuildCache.SizeBytes != 1100 || snapshot.BuildCache.ReclaimableBytes != 600 || snapshot.BuildCache.Active != 1 {
		t.Fatalf("unexpected build cache summary: %#v", snapshot.BuildCache)
	}
}
