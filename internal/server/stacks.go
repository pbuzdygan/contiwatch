package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"contiwatch/internal/config"
	"contiwatch/internal/dockerwatcher"
)

const (
	stacksBaseDir                  = "/data/stacks"
	stackActionTimeout             = 3 * time.Minute
	stackImageActionTimeout        = 10 * time.Minute
	remoteStackActionGraceDuration = 30 * time.Second
)

var stackNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
var envKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type stackSummary struct {
	Name              string `json:"name"`
	Status            string `json:"status"`
	ProjectConflict   string `json:"project_conflict,omitempty"`
	ContainersTotal   int    `json:"containers_total"`
	ContainersRunning int    `json:"containers_running"`
	ContainersStopped int    `json:"containers_stopped"`
	UpdatedAt         string `json:"updated_at"`
}

type stacksResponse struct {
	Scope  string         `json:"scope"`
	Stacks []stackSummary `json:"stacks"`
	Error  string         `json:"error,omitempty"`
}

type stackDetailResponse struct {
	Scope           string               `json:"scope"`
	Name            string               `json:"name"`
	ComposeYml      string               `json:"compose_yaml"`
	Env             string               `json:"env"`
	HasEnv          bool                 `json:"has_env"`
	UpdatedAt       string               `json:"updated_at"`
	EnvUpdatedAt    string               `json:"env_updated_at,omitempty"`
	ApplyStatus     string               `json:"apply_status"`
	FileApplyStatus stackFileApplyStatus `json:"file_apply_status"`
	History         *stackFileHistory    `json:"history,omitempty"`
	ProjectConflict string               `json:"project_conflict,omitempty"`
}

type stackSaveRequest struct {
	CreateOnly          bool   `json:"create_only,omitempty"`
	Scope               string `json:"scope"`
	Name                string `json:"name"`
	ComposeYml          string `json:"compose_yaml"`
	Env                 string `json:"env"`
	UseEnv              bool   `json:"use_env"`
	KeepPreviousCompose *bool  `json:"keep_previous_compose,omitempty"`
	KeepPreviousEnv     *bool  `json:"keep_previous_env,omitempty"`
}

type stackActionRequest struct {
	SubmissionID  string `json:"submission_id,omitempty"`
	AgentInstance string `json:"agent_instance,omitempty"`
	Scope         string `json:"scope"`
	Name          string `json:"name"`
	Action        string `json:"action"`
	ComposeYml    string `json:"compose_yaml"`
	Env           string `json:"env"`
	UseEnv        bool   `json:"use_env"`
}

type stackActionResponse struct {
	Name   string `json:"name"`
	Action string `json:"action"`
}

type stackValidateRequest struct {
	ComposeYml string `json:"compose_yaml"`
	Env        string `json:"env"`
	UseEnv     bool   `json:"use_env"`
}

type stackValidateResponse struct {
	Valid bool   `json:"valid"`
	Error string `json:"error,omitempty"`
}

func (s *Server) handleStacks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.agentMode {
		writeError(w, http.StatusForbidden, errors.New("stacks are disabled in agent mode"))
		return
	}
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	if scope == "" {
		writeError(w, http.StatusBadRequest, errors.New("scope is required"))
		return
	}
	serverType, serverName, err := parseScope(scope)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	cfg := s.store.Get()
	storageKey, err := resolveStackStorageKey(cfg, serverName)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	stacks, err := listStacksOnDisk(storageKey)
	if err != nil {
		writeJSON(w, http.StatusOK, stacksResponse{Scope: scope, Error: err.Error(), Stacks: []stackSummary{}})
		return
	}
	if serverType == "remote" && s.getServerInfoStatus(serverType, serverName) == "offline" {
		list := buildStackSummaries(stacks, nil)
		for i := range list {
			if list[i].ProjectConflict == "" {
				list[i].Status = "unknown"
			}
		}
		writeJSON(w, http.StatusOK, stacksResponse{Scope: scope, Error: "Remote server is offline; saved configuration is available.", Stacks: list})
		return
	}
	containers, contErr := s.listContainersByScope(r.Context(), cfg, serverType, serverName)
	list := buildStackSummaries(stacks, containers)
	if contErr != nil {
		writeJSON(w, http.StatusOK, stacksResponse{Scope: scope, Error: contErr.Error(), Stacks: list})
		return
	}
	writeJSON(w, http.StatusOK, stacksResponse{Scope: scope, Stacks: list})
}

func (s *Server) handleStackGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.agentMode {
		writeError(w, http.StatusForbidden, errors.New("stacks are disabled in agent mode"))
		return
	}
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if scope == "" || name == "" {
		writeError(w, http.StatusBadRequest, errors.New("scope and name are required"))
		return
	}
	serverType, serverName, err := parseScope(scope)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	storageKey, err := resolveStackStorageKey(s.store.Get(), serverName)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := validateStackSegment(name, "stack"); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if serverType == "" {
		writeError(w, http.StatusBadRequest, errors.New("invalid scope"))
		return
	}

	root, err := openStackRoot(storageKey, name, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	defer root.Close()
	s.stackEditorMu.Lock()
	detail, err := loadStackEditorDetail(root, name)
	if err == nil {
		setStackApplyStatus(root, serverType, &detail)
		var stacks []stackSummary
		stacks, err = listStacksOnDisk(storageKey)
		if err == nil {
			if conflict := checkStackProjectName(stackProjectNames(stacks)[composeProjectName(name)], name, false); conflict != nil {
				detail.ProjectConflict = conflict.Error()
			}
		}
	}
	s.stackEditorMu.Unlock()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	detail.Scope = scope
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleStackSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.agentMode {
		writeError(w, http.StatusForbidden, errors.New("stacks are disabled in agent mode"))
		return
	}
	var payload stackSaveRequest
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	payload.Scope = strings.TrimSpace(payload.Scope)
	payload.Name = strings.TrimSpace(payload.Name)
	if payload.Scope == "" || payload.Name == "" {
		writeError(w, http.StatusBadRequest, errors.New("scope and name are required"))
		return
	}
	if strings.TrimSpace(payload.ComposeYml) == "" {
		writeError(w, http.StatusBadRequest, errors.New("compose_yaml is required"))
		return
	}
	if payload.UseEnv {
		if err := validateEnvContent(payload.Env); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	serverType, serverName, err := parseScope(payload.Scope)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if serverType == "" {
		writeError(w, http.StatusBadRequest, errors.New("invalid scope"))
		return
	}
	storageKey, err := resolveStackStorageKey(s.store.Get(), serverName)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := validateStackSegment(payload.Name, "stack"); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	release, err := s.reserveStackFiles(storageKey, payload.Name)
	if err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	defer release()
	if len(payload.ComposeYml) > stackFileLimit || (payload.UseEnv && len(payload.Env) > stackFileLimit) {
		writeError(w, http.StatusBadRequest, errors.New("stack file exceeds the 4 MiB limit"))
		return
	}
	detail, err := s.saveManagedStack(serverType, storageKey, payload, listStacksOnDisk, openStackRoot)
	if err != nil {
		if errors.Is(err, errStackProjectConflict) || errors.Is(err, errStackAlreadyExists) {
			writeError(w, http.StatusConflict, err)
			return
		}
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"name": payload.Name, "saved_at": time.Now().Format(time.RFC3339),
		"server": serverName, "scope": payload.Scope,
		"updated_at": detail.UpdatedAt, "env_updated_at": detail.EnvUpdatedAt, "history": detail.History,
		"apply_status": detail.ApplyStatus, "file_apply_status": detail.FileApplyStatus,
	})
}

func (s *Server) handleStackValidate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.agentMode {
		writeError(w, http.StatusForbidden, errors.New("stacks are disabled in agent mode"))
		return
	}
	var payload stackValidateRequest
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(payload.ComposeYml) == "" {
		writeJSON(w, http.StatusOK, stackValidateResponse{Valid: false, Error: "compose_yaml is required"})
		return
	}
	if payload.UseEnv {
		if err := validateEnvContent(payload.Env); err != nil {
			writeJSON(w, http.StatusOK, stackValidateResponse{Valid: false, Error: err.Error()})
			return
		}
	}
	if err := runComposeConfigFromPayload(payload); err != nil {
		writeJSON(w, http.StatusOK, stackValidateResponse{Valid: false, Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, stackValidateResponse{Valid: true})
}

func (s *Server) handleStackAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	payload, err := s.decodeStackActionRequest(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if s.stackTargetOffline(payload) {
		writeError(w, http.StatusServiceUnavailable, errStackTargetOffline)
		return
	}

	cfg := s.store.Get()
	payload, release, err := s.prepareStackAction(cfg, payload, loadStackDetail, listStacksOnDisk)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errStackFilesInUse) || errors.Is(err, errStackJobConflict) || errors.Is(err, errStackProjectConflict) {
			status = http.StatusConflict
		}
		writeError(w, status, err)
		return
	}
	defer release()

	if s.agentMode {
		releaseCompose, err := s.agentCompose.reserveCompose()
		if err != nil {
			writeError(w, http.StatusConflict, err)
			return
		}
		defer releaseCompose()
	}

	// Synchronous endpoint kept for controllers older than 1.3.4 that call
	// agents directly; the UI uses the extendable /api/stacks/jobs flow.
	ctx, cancel := context.WithTimeout(context.Background(), s.stackActionTimeout(payload))
	defer cancel()
	var historyJob *stackJob
	if !s.agentMode && s.stackOperationHistory != nil {
		if id, err := newStackJobID(); err == nil {
			historyJob = &stackJob{id: id, name: payload.Name, scope: payload.Scope,
				action: payload.Action, startedAt: time.Now(), status: stackJobRunning, observe: s.observeStackOperation}
			s.observeStackOperation(historyJob)
		}
	}
	var executionJob *stackJob
	if payload.serverType == "local" {
		executionJob = historyJob
	}
	err = s.executeStackAction(ctx, cfg, payload, executionJob)
	if historyJob != nil {
		historyJob.finish(err)
		s.observeStackOperation(historyJob)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, stackActionResponse{Name: payload.Name, Action: payload.Action})
}

// parsedStackActionRequest is a validated stack action together with the
// resolved target server (controller mode only).
type parsedStackActionRequest struct {
	stackActionRequest
	serverType   string
	serverName   string
	storageKey   string
	remote       config.RemoteServer
	applyDigests stackFileDigests
}

func (p parsedStackActionRequest) storedServerName() string {
	if p.storageKey != "" {
		return p.storageKey
	}
	return p.serverName
}

// decodeStackActionRequest reads and validates a stack action request body.
// Agents require the compose payload; controllers require a valid scope.
func (s *Server) decodeStackActionRequest(r *http.Request) (parsedStackActionRequest, error) {
	var payload stackActionRequest
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		return parsedStackActionRequest{}, err
	}
	payload.Action = strings.TrimSpace(strings.ToLower(payload.Action))
	payload.Name = strings.TrimSpace(payload.Name)
	payload.Scope = strings.TrimSpace(payload.Scope)
	if payload.Name == "" || payload.Action == "" {
		return parsedStackActionRequest{}, errors.New("name and action are required")
	}
	if !isValidStackAction(payload.Action) {
		return parsedStackActionRequest{}, fmt.Errorf("unknown stack action: %s", payload.Action)
	}
	if err := validateStackSegment(payload.Name, "stack"); err != nil {
		return parsedStackActionRequest{}, err
	}
	if s.agentMode {
		if strings.TrimSpace(payload.ComposeYml) == "" {
			return parsedStackActionRequest{}, errors.New("compose_yaml is required")
		}
		sanitized, invalid := sanitizeEnvContent(payload.Env)
		payload.Env = sanitized
		if payload.UseEnv && len(invalid) > 0 {
			s.addLog("warn", fmt.Sprintf("stack %s env invalid lines ignored: %s", payload.Name, strings.Join(invalid, ", ")))
		}
		return parsedStackActionRequest{stackActionRequest: payload}, nil
	}
	if payload.Scope == "" {
		return parsedStackActionRequest{}, errors.New("scope is required")
	}
	serverType, serverName, err := parseScope(payload.Scope)
	if err != nil {
		return parsedStackActionRequest{}, err
	}
	return parsedStackActionRequest{stackActionRequest: payload, serverType: serverType, serverName: serverName}, nil
}

func agentDockerHost(cfg config.Config) string {
	if len(cfg.LocalServers) == 1 {
		return dockerHostFromSocket(cfg.LocalServers[0].Socket)
	}
	return ""
}

func buildStackSummaries(stacks []stackSummary, containers []dockerwatcher.ContainerInfo) []stackSummary {
	projects := stackProjectNames(stacks)
	grouped := map[string][]dockerwatcher.ContainerInfo{}
	for _, item := range containers {
		stack := strings.TrimSpace(item.Stack)
		if stack == "" || stack == "-" {
			continue
		}
		grouped[stack] = append(grouped[stack], item)
	}
	result := make([]stackSummary, 0, len(stacks))
	for _, item := range stacks {
		project := composeProjectName(item.Name)
		if err := checkStackProjectName(projects[project], item.Name, false); err != nil {
			item.Status = "project_conflict"
			item.ProjectConflict = err.Error()
			result = append(result, item)
			continue
		}
		list := grouped[project]
		running, stopped := countContainerStates(list)
		status := deriveStackStatus(list, running, stopped)
		summary := stackSummary{
			Name:              item.Name,
			Status:            status,
			ContainersTotal:   running + stopped,
			ContainersRunning: running,
			ContainersStopped: stopped,
			UpdatedAt:         item.UpdatedAt,
		}
		result = append(result, summary)
	}
	sort.Slice(result, func(i, j int) bool {
		return strings.ToLower(result[i].Name) < strings.ToLower(result[j].Name)
	})
	return result
}

func (s *Server) listContainersByScope(ctx context.Context, cfg config.Config, serverType, serverName string) ([]dockerwatcher.ContainerInfo, error) {
	if serverType == "local" {
		return s.listLocalContainers(ctx, cfg, serverName)
	}
	return s.listRemoteContainers(ctx, cfg, serverName)
}

func listStacksOnDisk(serverName string) ([]stackSummary, error) {
	if err := validateStackSegment(serverName, "server"); err != nil {
		return nil, err
	}
	base, err := os.OpenRoot(stacksBaseDir)
	if errors.Is(err, fs.ErrNotExist) {
		return []stackSummary{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer base.Close()
	root, err := base.OpenRoot(serverName)
	if errors.Is(err, fs.ErrNotExist) {
		return []stackSummary{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return listStacksInRoot(root)
}

func listStacksInRoot(root *os.Root) ([]stackSummary, error) {
	directory, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	entries, err := directory.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	result := []stackSummary{}
	for _, entry := range entries {
		if !entry.IsDir() || validateStackSegment(entry.Name(), "stack") != nil {
			continue
		}
		stat, err := root.Lstat(filepath.Join(entry.Name(), "docker-compose.yml"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !stat.Mode().IsRegular() {
			continue
		}
		updatedAt := stat.ModTime()
		if envStat, err := root.Stat(filepath.Join(entry.Name(), ".env")); err == nil && envStat.Mode().IsRegular() && envStat.ModTime().After(updatedAt) {
			updatedAt = envStat.ModTime()
		}
		result = append(result, stackSummary{Name: entry.Name(), UpdatedAt: updatedAt.Format(time.RFC3339)})
	}
	return result, nil
}

// postRemoteStackAction runs a stack action through the synchronous agent
// endpoint. The caller's context bounds the whole request.
func postRemoteStackAction(ctx context.Context, remote config.RemoteServer, request stackActionRequest) error {
	resp, err := doRemoteStackRequest(ctx, remote, http.MethodPost, "/api/stacks/action", request)
	if err != nil {
		return stackContextError(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return remoteStackResponseError(resp)
	}
	return nil
}

func runComposeFromStorage(ctx context.Context, cfg config.Config, payload parsedStackActionRequest, envFile string, job *stackJob) error {
	local, ok := findLocalServer(cfg.LocalServers, payload.serverName)
	if !ok {
		return errors.New("local server not found")
	}
	dir := stackDir(payload.storedServerName(), payload.Name)
	if _, err := os.Stat(filepath.Join(dir, "docker-compose.yml")); err != nil {
		return err
	}
	env := map[string]string{}
	if host := dockerHostFromSocket(local.Socket); host != "" {
		env["DOCKER_HOST"] = host
	}
	return runComposeAction(ctx, dir, payload.Name, payload.Action, env, envFile, job)
}

func runComposeFromPayload(ctx context.Context, payload stackActionRequest, dockerHost string, job *stackJob) error {
	tempDir, err := os.MkdirTemp("", "contiwatch-stack-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tempDir)
	if err := os.WriteFile(filepath.Join(tempDir, "docker-compose.yml"), []byte(payload.ComposeYml), 0o600); err != nil {
		return err
	}
	envFile := ""
	if payload.UseEnv {
		sanitized, _ := sanitizeEnvContent(payload.Env)
		envFile = filepath.Join(tempDir, ".env")
		if err := os.WriteFile(envFile, []byte(sanitized), 0o600); err != nil {
			return err
		}
	}
	env := map[string]string{}
	if dockerHost != "" {
		env["DOCKER_HOST"] = dockerHost
	}
	return runComposeAction(ctx, tempDir, payload.Name, payload.Action, env, envFile, job)
}

// runComposeAction runs a stack action until it completes or ctx ends. The
// context carries the whole action budget, so redeploy shares one deadline
// across its pull and up steps.
func runComposeAction(ctx context.Context, dir, projectName, action string, env map[string]string, envFile string, job *stackJob) error {
	projectName = composeProjectName(projectName)

	if action == "redeploy" {
		job.setStage("pull")
		if err := runComposeSingleAction(ctx, dir, projectName, "pull", env, envFile); err != nil {
			return fmt.Errorf("compose pull failed: %w", err)
		}
		job.setStage("up")
		if err := runComposeSingleAction(ctx, dir, projectName, "up", env, envFile); err != nil {
			return fmt.Errorf("compose up failed: %w", err)
		}
		return nil
	}
	job.setStage(action)
	return runComposeSingleAction(ctx, dir, projectName, action, env, envFile)
}

func runComposeSingleAction(ctx context.Context, dir, projectName, action string, env map[string]string, envFile string) error {
	args, err := buildComposeArgs(projectName, action, envFile)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Dir = dir
	cmd.Env = mergeComposeEnv(env, envFile)
	output, err := boundedComposeOutput(cmd)
	if ctx.Err() != nil {
		return stackContextError(ctx, ctx.Err())
	}
	if err != nil {
		return fmt.Errorf("compose failed: %s", strings.TrimSpace(output))
	}
	return nil
}

func composeActionTimeout(action string) time.Duration {
	switch action {
	case "up", "pull":
		return stackImageActionTimeout
	default:
		return stackActionTimeout
	}
}

// stackActionBudget is the initial time allowed for a whole stack action.
func stackActionBudget(action string) time.Duration {
	if action == "redeploy" {
		return composeActionTimeout("pull") + composeActionTimeout("up")
	}
	return composeActionTimeout(action)
}

// remoteStackActionTimeout outlives the agent-side budget so the agent can
// report its own result before the controller gives up.
func remoteStackActionTimeout(action string) time.Duration {
	return stackActionBudget(action) + remoteStackActionGraceDuration
}

func isValidStackAction(action string) bool {
	if action == "redeploy" {
		return true
	}
	_, err := buildComposeArgs("stack", action, "")
	return err == nil
}

func composeProjectName(name string) string {
	value := strings.ToLower(strings.TrimSpace(name))
	if value == "" {
		return "stack"
	}
	first := value[0]
	isAlphaNum := (first >= 'a' && first <= 'z') || (first >= '0' && first <= '9')
	if !isAlphaNum {
		return "s" + value
	}
	return value
}

func runComposeConfigFromPayload(payload stackValidateRequest) error {
	tempDir, err := os.MkdirTemp("", "contiwatch-stack-validate-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tempDir)
	if err := os.WriteFile(filepath.Join(tempDir, "docker-compose.yml"), []byte(payload.ComposeYml), 0o600); err != nil {
		return err
	}
	envFile := ""
	if payload.UseEnv {
		sanitized, _ := sanitizeEnvContent(payload.Env)
		envFile = filepath.Join(tempDir, ".env")
		if err := os.WriteFile(envFile, []byte(sanitized), 0o600); err != nil {
			return err
		}
	}
	return runComposeConfig(tempDir, envFile)
}

func runComposeConfig(dir, envFile string) error {
	args := []string{"compose"}
	if strings.TrimSpace(envFile) != "" {
		args = append(args, "--env-file", envFile)
	}
	args = append(args, "config", "--quiet")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Dir = dir
	cmd.Env = mergeComposeEnv(nil, envFile)
	output, err := boundedComposeOutput(cmd)
	if ctx.Err() == context.DeadlineExceeded {
		return errors.New("compose config timed out")
	}
	if err != nil {
		return fmt.Errorf("compose config failed: %s", strings.TrimSpace(output))
	}
	return nil
}

func buildComposeArgs(projectName, action, envFile string) ([]string, error) {
	args := []string{"compose"}
	if strings.TrimSpace(envFile) != "" {
		args = append(args, "--env-file", envFile)
	}
	args = append(args, "--project-name", projectName)
	switch action {
	case "up":
		return append(args, "up", "-d"), nil
	case "down":
		return append(args, "down"), nil
	case "pull":
		return append(args, "pull"), nil
	case "restart":
		return append(args, "restart"), nil
	case "start":
		return append(args, "start"), nil
	case "stop":
		return append(args, "stop"), nil
	case "kill":
		return append(args, "kill"), nil
	case "rm":
		return append(args, "rm", "-f", "-s"), nil
	default:
		return nil, errors.New("unknown action")
	}
}

func mergeComposeEnv(overrides map[string]string, envFile string) []string {
	blocked := map[string]struct{}{}
	if strings.TrimSpace(envFile) != "" {
		if content, err := os.ReadFile(envFile); err == nil {
			cleaned, _ := sanitizeEnvContent(string(content))
			for _, line := range strings.Split(cleaned, "\n") {
				trimmed := strings.TrimSpace(line)
				if trimmed == "" || strings.HasPrefix(trimmed, "#") {
					continue
				}
				if parts := strings.SplitN(trimmed, "=", 2); len(parts) == 2 {
					blocked[strings.TrimSpace(parts[0])] = struct{}{}
				}
			}
		}
	}
	for key := range overrides {
		blocked[key] = struct{}{}
	}

	env := make([]string, 0, len(os.Environ())+len(overrides))
	for _, item := range os.Environ() {
		key, _, found := strings.Cut(item, "=")
		if found {
			// Strip application credentials, while preserving Docker, TLS, proxy,
			// credential-helper and custom interpolation settings used by deployments.
			switch key {
			case "APP_PIN", "CONTIWATCH_APP_PIN", "CONTIWATCH_AGENT_TOKEN", "CONTIWATCH_GITHUB_TOKEN", "GITHUB_TOKEN":
				continue
			}
			if _, shouldUseEnvFile := blocked[key]; shouldUseEnvFile {
				continue
			}
		}
		env = append(env, item)
	}
	for key, value := range overrides {
		env = append(env, fmt.Sprintf("%s=%s", key, value))
	}
	return env
}

func stacksServerDir(serverName string) string {
	return filepath.Join(stacksBaseDir, serverName)
}

func stackDir(serverName, stackName string) string {
	return filepath.Join(stacksBaseDir, serverName, stackName)
}

func validateStackSegment(value, label string) error {
	if value == "" {
		return fmt.Errorf("%s name is required", label)
	}
	if !stackNamePattern.MatchString(value) {
		return fmt.Errorf("%s name must match [A-Za-z0-9_-]+", label)
	}
	return nil
}

func deleteStackDir(serverName, stackName string) error {
	if err := validateStackSegment(serverName, "server"); err != nil {
		return err
	}
	if err := validateStackSegment(stackName, "stack"); err != nil {
		return err
	}
	base, err := os.OpenRoot(stacksBaseDir)
	if err != nil {
		return err
	}
	defer base.Close()
	return base.RemoveAll(filepath.Join(serverName, stackName))
}

func validateEnvContent(content string) error {
	_, invalid := sanitizeEnvContent(content)
	if len(invalid) == 0 {
		return nil
	}
	return fmt.Errorf("invalid .env entries: %s", strings.Join(invalid, ", "))
}

func sanitizeEnvContent(content string) (string, []string) {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	var cleaned []string
	var invalid []string
	for idx, line := range lines {
		raw := line
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			cleaned = append(cleaned, raw)
			continue
		}
		if strings.ContainsRune(raw, 0) {
			invalid = append(invalid, fmt.Sprintf("line %d", idx+1))
			continue
		}
		parts := strings.SplitN(raw, "=", 2)
		if len(parts) != 2 {
			invalid = append(invalid, fmt.Sprintf("line %d", idx+1))
			continue
		}
		key := strings.TrimSpace(parts[0])
		if !envKeyPattern.MatchString(key) {
			invalid = append(invalid, fmt.Sprintf("line %d (%s)", idx+1, key))
			continue
		}
		value := parts[1]
		cleaned = append(cleaned, fmt.Sprintf("%s=%s", key, value))
	}
	return strings.Join(cleaned, "\n"), invalid
}

func prepareEnvFileFromDisk(serverName, stackName string) (string, []string, error) {
	root, err := openStackRoot(serverName, stackName, false)
	if err != nil {
		return "", nil, err
	}
	defer root.Close()
	data, err := readStackFile(root, ".env")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil, nil
		}
		return "", nil, err
	}
	cleaned, invalid := sanitizeEnvContent(string(data))
	path, err := writeTempEnvFile(cleaned)
	if err != nil {
		return "", nil, err
	}
	return path, invalid, nil
}

func writeTempEnvFile(content string) (string, error) {
	file, err := os.CreateTemp("", "contiwatch-env-*")
	if err != nil {
		return "", err
	}
	defer file.Close()
	if _, err := file.WriteString(content); err != nil {
		return "", err
	}
	return file.Name(), nil
}

func countContainerStates(list []dockerwatcher.ContainerInfo) (int, int) {
	running := 0
	stopped := 0
	for _, item := range list {
		state := strings.ToLower(strings.TrimSpace(item.State))
		switch state {
		case "running", "paused", "restarting":
			running++
		case "exited", "dead", "created", "oomkilled":
			stopped++
		default:
			stopped++
		}
	}
	return running, stopped
}

func deriveStackStatus(list []dockerwatcher.ContainerInfo, running, stopped int) string {
	total := running + stopped
	if total == 0 {
		return "not_deployed"
	}
	if running == total {
		return "running"
	}
	if running == 0 {
		return "stopped"
	}
	down := false
	for _, item := range list {
		state := strings.ToLower(strings.TrimSpace(item.State))
		if state == "exited" || state == "dead" || state == "oomkilled" {
			down = true
			break
		}
	}
	if down {
		return "degraded"
	}
	return "partial"
}
