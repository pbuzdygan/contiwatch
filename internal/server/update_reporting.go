package server

import (
	"fmt"
	"slices"
	"strings"

	"contiwatch/internal/config"
	"contiwatch/internal/dockerwatcher"
)

// updateFailureReason describes the stage without forwarding daemon or registry error text to Discord.
func updateFailureReason(message string) string {
	message = strings.TrimPrefix(message, "update failed: ")
	switch {
	case strings.HasPrefix(message, "update result unconfirmed:"):
		return "Agent response unavailable. Check the container's current state."
	case strings.HasPrefix(message, "pull update image:"):
		return "Image download failed before container replacement."
	case strings.HasPrefix(message, "inspect pulled image:"), strings.HasPrefix(message, "pulled image ID"):
		return "The downloaded image could not be verified before replacement."
	case strings.HasPrefix(message, "stop:"):
		return "Docker could not stop the previous container."
	case strings.HasPrefix(message, "remove:"):
		return "Docker could not remove the previous container."
	case strings.HasPrefix(message, "create:"):
		return "Docker could not create the replacement container."
	case strings.HasPrefix(message, "start:"):
		return "Docker could not start the replacement container."
	case strings.HasPrefix(message, "verify updated container"), strings.HasPrefix(message, "retry update"):
		return "The replacement could not be verified. Check its image and runtime state."
	default:
		return "The update did not complete. Check Docker state before retrying."
	}
}

func updateTargetLabel(value string) string {
	runes := []rune(strings.Join(strings.Fields(value), " "))
	if len(runes) > 80 {
		return string(runes[:80]) + "…"
	}
	return string(runes)
}

func (s *Server) reportManualUpdateFailure(cfg config.Config, serverName, scope, containerID string, err error) {
	name := shortID(containerID)
	s.lastScanMutex.Lock()
	for i := range s.lastScans {
		scan := &s.lastScans[i]
		if scan.ServerName == serverName && scan.Local == (scope == "local") {
			for _, entry := range scan.Containers {
				if entry.ID == containerID && entry.Name != "" {
					name = entry.Name
					break
				}
			}
			scan.Containers = slices.Clone(scan.Containers)
			markScanResultUpdateError(scan, containerID, err)
			break
		}
	}
	if s.lastScan.ServerName == serverName && s.lastScan.Local == (scope == "local") {
		s.lastScan.Containers = slices.Clone(s.lastScan.Containers)
		markScanResultUpdateError(&s.lastScan, containerID, err)
	}
	s.lastScanMutex.Unlock()

	reason := updateFailureReason(err.Error())
	s.addLog("error", fmt.Sprintf("update failed for %s on %s (%s): %s", updateTargetLabel(name), updateTargetLabel(serverName), scope, reason))
	if !s.agentMode {
		status := "failed"
		if strings.HasPrefix(err.Error(), "update result unconfirmed:") {
			status = "unconfirmed"
		}
		s.sendUpdateNotification(cfg, updateTargetLabel(serverName)+" ("+scope+")", dockerwatcher.UpdateResult{
			Name: updateTargetLabel(name), Message: status + " — " + reason,
		})
	}
}
