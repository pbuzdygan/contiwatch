package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"contiwatch/internal/config"
)

const remoteStackRecoveryRetention = 24 * time.Hour

type remoteStackJobRecord struct {
	ID         string
	AgentID    string
	Server     string
	StorageKey string `json:",omitempty"`
	Name       string
	Action     string
	Stage      string `json:",omitempty"`
	Target     [sha256.Size]byte
	Digests    stackFileDigests
	StartedAt  time.Time
	FinishedAt time.Time
	Status     stackJobStatus
}

func (s *Server) openStackJobState(create bool) (*os.Root, error) {
	if create {
		if err := os.MkdirAll(s.stackJobStateDir, 0o700); err != nil {
			return nil, err
		}
	}
	return os.OpenRoot(s.stackJobStateDir)
}

func (s *Server) writeRemoteStackRecord(record remoteStackJobRecord) error {
	root, err := s.openStackJobState(true)
	if err != nil {
		return err
	}
	defer root.Close()
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return writePrivateFileInRoot(root, record.ID+".json", data)
}

func (s *Server) rememberRemoteStackJob(job *stackJob, payload parsedStackActionRequest, agentID string) {
	if s.stackJobStateDir == "" {
		return
	}
	record := remoteStackJobRecord{
		ID: job.id, AgentID: agentID, Server: payload.serverName, Name: payload.Name,
		StorageKey: payload.storedServerName(),
		Action:     payload.Action, StartedAt: job.startedAt, Status: stackJobRunning,
		Target: sha256.Sum256([]byte(payload.remote.URL)), Digests: payload.applyDigests,
	}
	if err := s.writeRemoteStackRecord(record); err != nil {
		s.addLog("warn", "Unable to save remote stack job for recovery")
		return
	}
	job.recovery = &record
}

func (s *Server) finishRemoteStackRecord(job *stackJob, err error) {
	if job.recovery == nil {
		return
	}
	record := *job.recovery
	record.FinishedAt = time.Now()
	job.mu.Lock()
	if isValidStackAction(job.stage) {
		record.Stage = job.stage
	}
	job.mu.Unlock()
	switch {
	case err == nil:
		record.Status = stackJobSucceeded
	case errors.Is(err, errStackJobUnconfirmed):
		record.Status = stackJobUnconfirmed
	default:
		record.Status = stackJobFailed
	}
	if err := s.writeRemoteStackRecord(record); err != nil {
		s.addLog("warn", "Unable to save remote stack job outcome")
		// Avoid replaying an already completed action's local bookkeeping.
		s.expireRemoteStackRecord(record.ID+".json", 0)
		return
	}
	s.expireRemoteStackRecord(record.ID+".json", stackJobRetention)
}

func (s *Server) expireRemoteStackRecord(file string, delay time.Duration) {
	time.AfterFunc(delay, func() {
		root, err := s.openStackJobState(false)
		if err != nil {
			return
		}
		defer root.Close()
		_ = root.Remove(file)
	})
}

func (s *Server) restoreRemoteStackJobs(cfg config.Config) {
	root, err := s.openStackJobState(false)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		s.addLog("warn", "Unable to open remote stack job state")
		return
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return
	}
	now := time.Now()
	for _, entry := range entries {
		file := entry.Name()
		id := strings.TrimSuffix(file, ".json")
		if file == id || len(id) != 32 {
			continue
		}
		if _, err := hex.DecodeString(id); err != nil {
			continue
		}
		data, err := readPrivateStackFile(root, file, 4096)
		var record remoteStackJobRecord
		if err != nil || json.Unmarshal(data, &record) != nil || record.ID != id ||
			len(record.AgentID) == 0 || len(record.AgentID) > 256 ||
			record.Server == "" ||
			validateStackSegment(record.Name, "stack") != nil || !isValidStackAction(record.Action) {
			continue
		}
		if record.Status == stackJobRunning {
			if now.Sub(record.StartedAt) > remoteStackRecoveryRetention {
				_ = root.Remove(file)
				continue
			}
			s.restoreRunningRemoteStackJob(cfg, record)
			continue
		}
		remaining := stackJobRetention - now.Sub(record.FinishedAt)
		if remaining <= 0 {
			_ = root.Remove(file)
			continue
		}
		s.restoreFinishedRemoteStackJob(record)
		s.expireRemoteStackRecord(file, remaining)
	}
}

func (s *Server) restoreFinishedRemoteStackJob(record remoteStackJobRecord) {
	_, deadline := newExtendableDeadline(context.Background(), 0)
	deadline.Stop()
	job := &stackJob{
		id: record.ID, name: record.Name, action: record.Action, scope: "remote:" + record.Server,
		startedAt: record.StartedAt, finishedAt: record.FinishedAt, deadline: deadline, status: record.Status, stage: record.Stage,
	}
	switch record.Status {
	case stackJobSucceeded:
	case stackJobFailed:
		job.err = "Remote stack action failed"
	default:
		job.status = stackJobUnconfirmed
		job.err = errStackJobUnconfirmed.Error()
	}
	s.stackJobs.mu.Lock()
	s.stackJobs.jobs[job.id] = job
	s.stackJobs.mu.Unlock()
	s.observeStackOperation(job)
}

func (s *Server) restoreRunningRemoteStackJob(cfg config.Config, record remoteStackJobRecord) {
	storageKey := record.StorageKey
	if storageKey == "" {
		storageKey = record.Server
	}
	var remote config.RemoteServer
	for _, candidate := range cfg.RemoteServers {
		if stackStorageKey(cfg, candidate.Name) == storageKey {
			remote = candidate
			break
		}
	}
	if remote.Name == "" || validateStackSegment(storageKey, "server") != nil || sha256.Sum256([]byte(remote.URL)) != record.Target {
		record.Status = stackJobUnconfirmed
		record.FinishedAt = time.Now()
		if err := s.writeRemoteStackRecord(record); err != nil {
			s.addLog("warn", "Unable to save remote stack job outcome")
		}
		s.expireRemoteStackRecord(record.ID+".json", stackJobRetention)
		s.restoreFinishedRemoteStackJob(record)
		return
	}

	key := stackProjectKey(storageKey, record.Name)
	if _, busy := s.stackActionsInUse.LoadOrStore(key, struct{}{}); busy {
		return
	}
	releaseFiles := func() {}
	if record.Action == "rm" {
		var err error
		releaseFiles, err = s.reserveStackFiles(storageKey, record.Name)
		if err != nil {
			s.stackActionsInUse.Delete(key)
			return
		}
	}
	release := func() {
		releaseFiles()
		s.stackActionsInUse.Delete(key)
	}
	scope := "remote:" + remote.Name
	record.Server, record.StorageKey = remote.Name, storageKey
	spec := stackJobSpec{key: key, scope: scope, name: record.Name,
		action: record.Action, timeout: remoteStackActionTimeout(record.Action), observe: s.observeStackOperation}
	payload := parsedStackActionRequest{
		stackActionRequest: stackActionRequest{Name: record.Name, Action: record.Action, Scope: scope},
		serverName:         remote.Name, storageKey: storageKey, serverType: "remote", remote: remote, applyDigests: record.Digests,
	}
	_, err := s.stackJobs.startWithID(record.ID, record.StartedAt, spec, func(ctx context.Context, job *stackJob) error {
		defer release()
		job.recovery = &record
		err := resumeRemoteStackJob(ctx, job, remote, record.AgentID, "")
		if err == nil {
			s.completeStackAction(payload)
		}
		s.finishRemoteStackRecord(job, err)
		return err
	})
	if err != nil {
		release()
	}
}
