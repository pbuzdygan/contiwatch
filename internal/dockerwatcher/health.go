package dockerwatcher

import (
	"context"
	"strings"

	"github.com/moby/moby/client"
)

type DockerStorageSummary struct {
	Count            int   `json:"count"`
	Active           int   `json:"active"`
	SizeBytes        int64 `json:"size_bytes"`
	ReclaimableBytes int64 `json:"reclaimable_bytes"`
}

type DockerHealthSnapshot struct {
	EngineVersion       string               `json:"engine_version"`
	APIVersion          string               `json:"api_version"`
	OperatingSystem     string               `json:"operating_system"`
	Architecture        string               `json:"architecture"`
	KernelVersion       string               `json:"kernel_version"`
	StorageDriver       string               `json:"storage_driver"`
	LoggingDriver       string               `json:"logging_driver"`
	DockerRootDir       string               `json:"docker_root_dir"`
	CPUs                int                  `json:"cpus"`
	MemoryBytes         int64                `json:"memory_bytes"`
	ContainersRunning   int                  `json:"containers_running"`
	ContainersStopped   int                  `json:"containers_stopped"`
	ContainersPaused    int                  `json:"containers_paused"`
	ContainersUnhealthy int                  `json:"containers_unhealthy"`
	Images              DockerStorageSummary `json:"images"`
	Containers          DockerStorageSummary `json:"containers"`
	Volumes             DockerStorageSummary `json:"volumes"`
	BuildCache          DockerStorageSummary `json:"build_cache"`
	Warnings            []string             `json:"warnings,omitempty"`
}

func (w *Watcher) DockerHealth(ctx context.Context) (DockerHealthSnapshot, error) {
	result, err := w.client.Info(ctx, client.InfoOptions{})
	if err != nil {
		return DockerHealthSnapshot{}, err
	}
	info := result.Info
	version, err := w.client.ServerVersion(ctx, client.ServerVersionOptions{})
	if err != nil {
		return DockerHealthSnapshot{}, err
	}

	snapshot := DockerHealthSnapshot{
		EngineVersion:     info.ServerVersion,
		APIVersion:        version.APIVersion,
		OperatingSystem:   info.OperatingSystem,
		Architecture:      info.Architecture,
		KernelVersion:     info.KernelVersion,
		StorageDriver:     info.Driver,
		LoggingDriver:     info.LoggingDriver,
		DockerRootDir:     info.DockerRootDir,
		CPUs:              info.NCPU,
		MemoryBytes:       info.MemTotal,
		ContainersRunning: info.ContainersRunning,
		ContainersStopped: info.ContainersStopped,
		ContainersPaused:  info.ContainersPaused,
		Images:            DockerStorageSummary{Count: info.Images},
		Warnings:          append([]string(nil), info.Warnings...),
	}

	containers, listErr := w.listContainers(ctx)
	if listErr != nil {
		snapshot.Warnings = append(snapshot.Warnings, "container health status unavailable")
	} else {
		for _, item := range containers {
			if strings.Contains(strings.ToLower(item.Status), "(unhealthy)") {
				snapshot.ContainersUnhealthy++
			}
		}
	}

	usage, usageErr := w.client.DiskUsage(ctx, client.DiskUsageOptions{Containers: true, Images: true, Volumes: true, BuildCache: true})
	if usageErr != nil {
		snapshot.Warnings = append(snapshot.Warnings, "Docker storage usage unavailable")
		return snapshot, nil
	}
	snapshot.Images = storageSummary(usage.Images.TotalCount, usage.Images.ActiveCount, usage.Images.TotalSize, usage.Images.Reclaimable)
	snapshot.Containers = storageSummary(usage.Containers.TotalCount, usage.Containers.ActiveCount, usage.Containers.TotalSize, usage.Containers.Reclaimable)
	snapshot.Volumes = storageSummary(usage.Volumes.TotalCount, usage.Volumes.ActiveCount, usage.Volumes.TotalSize, usage.Volumes.Reclaimable)
	snapshot.BuildCache = storageSummary(usage.BuildCache.TotalCount, usage.BuildCache.ActiveCount, usage.BuildCache.TotalSize, usage.BuildCache.Reclaimable)
	return snapshot, nil
}

func storageSummary(count, active, size, reclaimable int64) DockerStorageSummary {
	return DockerStorageSummary{Count: int(count), Active: int(active), SizeBytes: size, ReclaimableBytes: reclaimable}
}
