package server

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"contiwatch/internal/config"
	"contiwatch/internal/dockerwatcher"
)

func TestFleetObservationsSurviveFailedScansAndLocalBatches(t *testing.T) {
	observed := time.Now().Add(-time.Hour)
	local := dockerwatcher.ScanResult{
		ServerName: "local", ServerURL: "/fixture.sock", Local: true, CheckedAt: observed,
		Containers: []dockerwatcher.ContainerStatus{{ID: "local-app", UpdateAvailable: true}},
	}
	remote := dockerwatcher.ScanResult{
		ServerName: "agent", ServerURL: "http://agent.invalid", CheckedAt: observed,
		Containers: []dockerwatcher.ContainerStatus{{ID: "remote-app", UpdateAvailable: true}},
	}
	s := &Server{lastScans: []dockerwatcher.ScanResult{local, remote}}
	cfg := config.Config{
		LocalServers:  []config.LocalServer{{Name: local.ServerName, Socket: local.ServerURL}},
		RemoteServers: []config.RemoteServer{{Name: remote.ServerName, URL: remote.ServerURL}},
	}
	s.storeLocalScanBatch([]dockerwatcher.ScanResult{{
		ServerName: local.ServerName, ServerURL: local.ServerURL, Local: true, CheckedAt: time.Now(), Error: "Docker unavailable",
	}})
	s.updateLastScans(dockerwatcher.ScanResult{
		ServerName: remote.ServerName, ServerURL: remote.ServerURL, CheckedAt: time.Now(), Error: "Agent unavailable",
	})
	results := s.buildAggregateResults(cfg)
	if len(results) != 2 {
		t.Fatalf("want two observations, got %+v", results)
	}
	for i, want := range []dockerwatcher.ScanResult{local, remote} {
		got := results[i]
		if got.Error == "" || !got.CheckedAt.Equal(observed) || len(got.Containers) != 1 || got.Containers[0].ID != want.Containers[0].ID {
			t.Fatalf("want the last observation alongside the new error for %s, got %+v", want.ServerName, got)
		}
	}
	s.storeLocalScanBatch(nil)
	if got := s.buildAggregateResults(cfg)[1]; len(got.Containers) != 1 {
		t.Fatalf("a batch without local servers must retain the remote observation, got %+v", got)
	}
	cfg.RemoteServers[0].URL = "http://replacement.invalid"
	if got := s.buildAggregateResults(cfg)[1]; len(got.Containers) != 0 {
		t.Fatalf("a replacement endpoint must not inherit the previous observation, got %+v", got)
	}
	s.updateLastScans(dockerwatcher.ScanResult{ServerName: remote.ServerName, ServerURL: remote.ServerURL, CheckedAt: time.Now()})
	cfg.RemoteServers[0].URL = remote.ServerURL
	if got := s.buildAggregateResults(cfg)[1]; len(got.Containers) != 0 || got.Error != "" {
		t.Fatalf("a successful empty scan must replace the stale observation, got %+v", got)
	}
}

func TestQueueScanEventUsesLatestRecordedUpdateOutcome(t *testing.T) {
	history, err := openOperationHistory(filepath.Join(t.TempDir(), "update_history.json"))
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan streamEvent, 1)
	s := &Server{updateOperationHistory: history, serverInfoSubs: map[chan streamEvent]struct{}{events: {}}}
	now := time.Now()
	entry := operationHistoryEntry{
		ID: "latest", Scope: "remote:agent", ContainerID: "app", Status: stackJobUnconfirmed, StartedAt: now,
	}
	if err := history.put(entry, now); err != nil {
		t.Fatal(err)
	}
	scan := dockerwatcher.ScanResult{
		ServerName: "agent", Containers: []dockerwatcher.ContainerStatus{{
			ID: "app", UpdateHistoryID: "ignored", LastUpdateStatus: "succeeded",
		}},
	}
	s.broadcastScanResult(scan)
	select {
	case event := <-events:
		var result dockerwatcher.ScanResult
		if err := json.Unmarshal(event.Data, &result); err != nil {
			t.Fatal(err)
		}
		container := result.Containers[0]
		if event.Event != "scan_result" || container.UpdateHistoryID != entry.ID || container.LastUpdateStatus != string(entry.Status) {
			t.Fatalf("want the same update result as history, got %+v", container)
		}
	default:
		t.Fatal("no scan event was broadcast")
	}
	if scan.Containers[0].LastUpdateStatus != "succeeded" {
		t.Fatal("stream enrichment must not mutate the observation")
	}
}
