package server

import (
	"context"
	"slices"
	"strings"
	"time"

	"contiwatch/internal/config"
	"contiwatch/internal/dockerwatcher"
)

type scheduledUpdateContextKey struct{}

func scanUpdateTrigger(ctx context.Context) string {
	if ctx.Value(scheduledUpdateContextKey{}) == true {
		return "scheduled"
	}
	return "scan"
}

func (s *Server) updateHistoryTarget(isRemote bool, serverName, containerID string) dockerwatcher.ContainerStatus {
	s.lastScanMutex.RLock()
	defer s.lastScanMutex.RUnlock()
	for _, scan := range s.lastScans {
		if scan.ServerName == serverName && scan.Local != isRemote {
			for _, target := range scan.Containers {
				if target.ID == containerID {
					return target
				}
			}
			break
		}
	}
	return dockerwatcher.ContainerStatus{ID: containerID}
}

func (s *Server) beginUpdateHistory(scope, trigger string, target dockerwatcher.ContainerStatus) *operationHistoryEntry {
	if s.updateOperationHistory == nil {
		return nil
	}
	id, err := newStackJobID()
	if err != nil {
		s.addLog("warn", "Unable to generate update operation ID")
		return nil
	}
	entry := &operationHistoryEntry{
		ID: id, Scope: boundedOperationName(scope), Trigger: trigger,
		Name: boundedOperationName(target.Name), ContainerID: boundedOperationName(target.ID),
		Status: stackJobRunning, StartedAt: time.Now(),
	}
	s.saveUpdateHistory(*entry)
	return entry
}

func (s *Server) saveUpdateHistory(entry operationHistoryEntry) {
	if err := s.updateOperationHistory.put(entry, time.Now()); err != nil {
		s.addLog("warn", "Unable to persist update operation history")
	}
}

func (s *Server) finishUpdateHistory(entry *operationHistoryEntry, result dockerwatcher.UpdateResult, err error) {
	if entry == nil {
		return
	}
	now := time.Now()
	entry.FinishedAt = &now
	if entry.Name == "" {
		entry.Name = boundedOperationName(result.Name)
		if entry.Name == "" {
			entry.Name = shortID(entry.ContainerID)
		}
	}
	switch {
	case err != nil:
		entry.Status = stackJobFailed
		if strings.HasPrefix(err.Error(), "update result unconfirmed:") {
			entry.Status = stackJobUnconfirmed
		}
		entry.Stage = updateFailureReason(err.Error())
	case result.Updated:
		entry.Status = stackJobSucceeded
		entry.Stage = "Replacement verified"
		entry.ReplacementID = boundedOperationName(result.ID)
	default:
		entry.Status = "skipped"
		entry.Stage = "Container was not updated"
	}
	s.saveUpdateHistory(*entry)
}

func (s *Server) confirmUpdateHistory(
	ctx context.Context, entry *operationHistoryEntry, remote config.RemoteServer, target dockerwatcher.ContainerStatus,
) (dockerwatcher.ScanResult, error) {
	if entry != nil {
		entry.Stage = "Waiting for agent restart"
		s.saveUpdateHistory(*entry)
	}
	refreshed, err := s.waitForRemoteUpdateConfirmation(ctx, remote, target)
	if entry == nil {
		return refreshed, err
	}
	if err != nil {
		now := time.Now()
		entry.FinishedAt = &now
		entry.Status = stackJobUnconfirmed
		entry.Stage = "Agent restart could not be verified"
		s.saveUpdateHistory(*entry)
		return refreshed, err
	}
	for _, container := range refreshed.Containers {
		if remoteUpdateConfirmed(container, target) {
			s.finishUpdateHistory(entry, dockerwatcher.UpdateResult{
				ID: container.ID, Name: container.Name, Updated: true,
			}, nil)
			break
		}
	}
	return refreshed, nil
}

func remoteUpdateConfirmed(container, target dockerwatcher.ContainerStatus) bool {
	return target.Name != "" && container.Name == target.Name && container.ID != "" &&
		container.ID != target.ID && container.Updated && !container.UpdateAvailable
}

func (s *Server) addUpdateHistoryLinks(results []dockerwatcher.ScanResult) {
	type updateTarget struct{ scope, id string }
	latest := make(map[updateTarget]operationHistoryEntry)
	var entries []operationHistoryEntry
	if s.updateOperationHistory != nil {
		entries = s.updateOperationHistory.list()
	}
	for _, entry := range entries {
		for _, id := range []string{entry.ContainerID, entry.ReplacementID} {
			key := updateTarget{entry.Scope, id}
			if id != "" && latest[key].ID == "" {
				latest[key] = entry
			}
		}
	}
	for i := range results {
		scan := &results[i]
		scope := boundedOperationName(scanKey(scan.Local, scan.ServerName))
		for j, container := range scan.Containers {
			entry := latest[updateTarget{scope, container.ID}]
			if entry.ID == container.UpdateHistoryID && string(entry.Status) == container.LastUpdateStatus {
				continue
			}
			// Aggregate and stream response metadata must not change the stored observation.
			scan.Containers = slices.Clone(scan.Containers)
			for k := j; k < len(scan.Containers); k++ {
				container := &scan.Containers[k]
				entry := latest[updateTarget{scope, container.ID}]
				container.UpdateHistoryID = entry.ID
				container.LastUpdateStatus = string(entry.Status)
			}
			break
		}
	}
}
