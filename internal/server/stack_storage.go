package server

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"contiwatch/internal/config"
)

const stackFileLimit = 4 * 1024 * 1024

func openStackRoot(serverName, stackName string, create bool) (*os.Root, error) {
	if err := validateStackSegment(serverName, "server"); err != nil {
		return nil, err
	}
	if err := validateStackSegment(stackName, "stack"); err != nil {
		return nil, err
	}
	if create {
		if err := os.MkdirAll(stacksBaseDir, 0o700); err != nil {
			return nil, err
		}
	}
	base, err := os.OpenRoot(stacksBaseDir)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	relative := filepath.Join(serverName, stackName)
	if create {
		if err := base.MkdirAll(relative, 0o700); err != nil {
			return nil, err
		}
	}
	return base.OpenRoot(relative)
}

func readStackFile(root *os.Root, name string) ([]byte, error) {
	return readPrivateStackFile(root, name, stackFileLimit)
}

func readPrivateStackFile(root *os.Root, name string, limit int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("stack file must be a regular file, not a link or device")
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("stack file must be a regular file")
	}
	if err := file.Chmod(0o600); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("stack file exceeds its storage limit")
	}
	return data, nil
}

func loadStackDetail(serverName, stackName string) (stackDetailResponse, error) {
	root, err := openStackRoot(serverName, stackName, false)
	if err != nil {
		return stackDetailResponse{}, err
	}
	defer root.Close()
	return loadStackDetailFromRoot(root, stackName)
}

func loadStackDetailFromRoot(root *os.Root, stackName string) (stackDetailResponse, error) {
	if err := root.Chmod(".", 0o700); err != nil {
		return stackDetailResponse{}, err
	}
	if err := recoverStackSave(root); err != nil {
		return stackDetailResponse{}, err
	}
	content, err := readStackFile(root, "docker-compose.yml")
	if err != nil {
		return stackDetailResponse{}, err
	}
	detail := stackDetailResponse{Name: stackName, ComposeYml: string(content)}
	env, err := readStackFile(root, ".env")
	if err == nil {
		detail.Env = string(env)
		detail.HasEnv = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return stackDetailResponse{}, err
	}
	setStackFileDates(root, &detail)
	return detail, nil
}

func writePrivateFileAtomically(path string, data []byte) error {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer root.Close()
	return writePrivateFileInRoot(root, filepath.Base(path), data)
}

func writePrivateFileInRoot(root *os.Root, name string, data []byte) error {
	if len(data) > stackFileLimit {
		return errors.New("stack file exceeds the 4 MiB limit")
	}
	return replacePrivateStackFile(root, name, data)
}

func replacePrivateStackFile(root *os.Root, name string, data []byte) error {
	token, err := generateToken(16)
	if err != nil {
		return err
	}
	return replacePrivateStackFileWithTemp(root, name, ".contiwatch-stack-"+token+".tmp", data)
}

func replacePrivateStackFileWithTemp(root *os.Root, name, temporary string, data []byte) error {
	file, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		_ = file.Close()
		_ = root.Remove(temporary)
	}()
	if err := file.Chmod(0o600); err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return root.Rename(temporary, name)
}

var errStackFilesInUse = errors.New("stack files are in use; retry after the current save or action finishes")
var errStackAlreadyExists = errors.New("a stack with this name already exists on this server")
var errStackTargetOffline = errors.New("remote server is offline. Compose action was not submitted")

func (s *Server) stackTargetOffline(payload parsedStackActionRequest) bool {
	return !s.agentMode && payload.serverType == "remote" && s.getServerInfoStatus("remote", payload.serverName) == "offline"
}

func (s *Server) saveManagedStack(serverType, serverName string, payload stackSaveRequest, list func(string) ([]stackSummary, error), open func(string, string, bool) (*os.Root, error)) (stackDetailResponse, error) {
	// Serialize the collision check and file creation across differently named
	// stacks that map to the same Compose project.
	s.stackEditorMu.Lock()
	defer s.stackEditorMu.Unlock()
	stacks, err := list(serverName)
	if err != nil {
		return stackDetailResponse{}, err
	}
	projectNames := stackProjectNames(stacks)[composeProjectName(payload.Name)]
	if err := checkStackProjectName(projectNames, payload.Name, !payload.CreateOnly); err != nil {
		return stackDetailResponse{}, err
	}
	root, err := open(serverName, payload.Name, true)
	if err != nil {
		return stackDetailResponse{}, err
	}
	defer root.Close()
	if payload.CreateOnly {
		// Check the active revision after recovering an interrupted first save.
		if err := recoverStackSave(root); err != nil {
			return stackDetailResponse{}, err
		}
		if _, err := root.Lstat("docker-compose.yml"); err == nil {
			return stackDetailResponse{}, errStackAlreadyExists
		} else if !errors.Is(err, fs.ErrNotExist) {
			return stackDetailResponse{}, err
		}
	}
	detail, err := saveStackEditorFiles(root, payload)
	if err == nil {
		setStackApplyStatus(root, serverType, &detail)
	}
	return detail, err
}

// reserveStackFiles coordinates writers and action submission for a stored stack.
// Local actions reserve the original directory because Compose can read .env
// as both interpolation input and a service env_file in either redeploy step.
func (s *Server) reserveStackFiles(serverName, stackName string) (func(), error) {
	key := filepath.Join(serverName, stackName)
	if _, loaded := s.stackFilesInUse.LoadOrStore(key, struct{}{}); loaded {
		return nil, errStackFilesInUse
	}
	return func() { s.stackFilesInUse.Delete(key) }, nil
}

func (s *Server) prepareStackAction(cfg config.Config, payload parsedStackActionRequest, load func(string, string) (stackDetailResponse, error), list func(string) ([]stackSummary, error)) (parsedStackActionRequest, func(), error) {
	if s.agentMode {
		return payload, func() {}, nil
	}
	storageKey, err := resolveStackStorageKey(cfg, payload.serverName)
	if err != nil {
		return payload, nil, err
	}
	payload.storageKey = storageKey
	// Serialize synchronous and background actions while allowing remote saves.
	key := stackProjectKey(storageKey, payload.Name)
	s.stackEditorMu.RLock()
	stacks, err := list(storageKey)
	s.stackEditorMu.RUnlock()
	if err != nil {
		return payload, nil, err
	}
	if err := checkStackProjectName(stackProjectNames(stacks)[composeProjectName(payload.Name)], payload.Name, false); err != nil {
		return payload, nil, err
	}
	if _, loaded := s.stackActionsInUse.LoadOrStore(key, struct{}{}); loaded {
		return payload, nil, errStackJobConflict
	}
	prepared, releaseFiles, err := s.prepareStackActionFiles(cfg, payload, load)
	if err != nil {
		s.stackActionsInUse.Delete(key)
		return prepared, nil, err
	}
	return prepared, func() {
		releaseFiles()
		s.stackActionsInUse.Delete(key)
	}, nil
}

func (s *Server) prepareStackActionFiles(cfg config.Config, payload parsedStackActionRequest, load func(string, string) (stackDetailResponse, error)) (parsedStackActionRequest, func(), error) {
	release, err := s.reserveStackFiles(payload.storedServerName(), payload.Name)
	if err != nil {
		return payload, nil, err
	}
	if payload.serverType == "remote" {
		remote, ok := findRemoteServer(cfg.RemoteServers, payload.serverName)
		if !ok || remote.URL == "" {
			release()
			return payload, nil, errors.New("remote server is not configured")
		}
		payload.remote = remote
	}
	// Reading can roll back an interrupted save, even for actions that do not
	// record an applied configuration. Serialize recovery with editor reads.
	s.stackEditorMu.Lock()
	snapshot, err := load(payload.storedServerName(), payload.Name)
	s.stackEditorMu.Unlock()
	if err != nil {
		release()
		return payload, nil, err
	}
	if appliesStackConfiguration(payload.Action) {
		payload.applyDigests = stackConfigurationFileDigests(snapshot)
	}
	if payload.serverType == "local" {
		return payload, release, nil
	}
	payload.ComposeYml = snapshot.ComposeYml
	payload.Env = snapshot.Env
	payload.UseEnv = snapshot.HasEnv
	if payload.Action == "rm" {
		// Successful removal also deletes the stored project.
		return payload, release, nil
	}
	release()
	return payload, func() {}, nil
}
