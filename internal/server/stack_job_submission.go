package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"contiwatch/internal/config"
)

const stackJobSubmissionPath = "/api/stacks/jobs/submission"

var errRetryRemoteStackSubmission = errors.New("agent did not confirm stack submission")

type stackJobSubmissionCapability struct {
	Instance string `json:"instance"`
}

func validStackJobID(id string) bool {
	if len(id) != 32 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func stackSubmissionDigest(request stackActionRequest) [sha256.Size]byte {
	files := stackConfigurationDigest(request.ComposeYml, request.Env, request.UseEnv)
	return sha256.Sum256(append(files[:], (request.Name + "\x00" + request.Action + "\x00" + request.Scope)...))
}

func (s *Server) handleStackJobSubmission(w http.ResponseWriter, r *http.Request) {
	if !s.agentMode || s.stackJobs.instance == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, stackJobSubmissionCapability{Instance: s.stackJobs.instance})
	case http.MethodPost:
		s.handleStackJobStart(w, r, true)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func remoteStackSubmissionInstance(ctx context.Context, remote config.RemoteServer) string {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	resp, err := doRemoteStackRequest(ctx, remote, http.MethodGet, stackJobSubmissionPath, nil)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var capability stackJobSubmissionCapability
	if resp.StatusCode != http.StatusOK ||
		json.NewDecoder(io.LimitReader(resp.Body, 1024)).Decode(&capability) != nil ||
		!validStackJobID(capability.Instance) {
		return ""
	}
	return capability.Instance
}

func submitRemoteStackJob(ctx context.Context, remote config.RemoteServer, request stackActionRequest) (stackJobView, error) {
	for attempt := 0; attempt < 2; attempt++ {
		attemptCtx, cancel := context.WithTimeout(ctx, stackJobStartTimeout/2)
		view, err := sendRemoteStackSubmission(attemptCtx, remote, request)
		cancel()
		if !errors.Is(err, errRetryRemoteStackSubmission) {
			if err != nil && attempt > 0 {
				return stackJobView{}, errStackJobUnconfirmed
			}
			return view, err
		}
		if ctx.Err() != nil {
			break
		}
	}
	return stackJobView{}, errStackJobUnconfirmed
}

func sendRemoteStackSubmission(ctx context.Context, remote config.RemoteServer, request stackActionRequest) (stackJobView, error) {
	resp, err := doRemoteStackRequest(ctx, remote, http.MethodPost, stackJobSubmissionPath, request)
	if err != nil {
		return stackJobView{}, errRetryRemoteStackSubmission
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusPreconditionFailed || resp.StatusCode == http.StatusNotFound:
		// The agent instance or its capabilities changed during submission.
		return stackJobView{}, errStackJobUnconfirmed
	case resp.StatusCode >= 500:
		return stackJobView{}, errRetryRemoteStackSubmission
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return stackJobView{}, remoteStackResponseError(resp)
	}
	view, err := decodeStackJobView(resp)
	if err != nil || view.ID != request.SubmissionID {
		return stackJobView{}, errRetryRemoteStackSubmission
	}
	return view, nil
}
