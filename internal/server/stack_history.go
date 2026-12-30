package server

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"time"
)

const stackHistoryFile = ".contiwatch-previous.json"

// JSON escaping can expand each input byte to at most six bytes.
const stackHistoryLimit = 12*stackFileLimit + 4096

type stackFileVersion struct {
	Content string `json:"content"`
	Present bool   `json:"present"`
}

type stackFileHistory struct {
	KeepCompose bool              `json:"keep_compose"`
	KeepEnv     bool              `json:"keep_env"`
	Compose     *stackFileVersion `json:"compose,omitempty"`
	Env         *stackFileVersion `json:"env,omitempty"`
}

func readStackHistory(root *os.Root) (stackFileHistory, error) {
	var history stackFileHistory
	data, err := readPrivateStackFile(root, stackHistoryFile, stackHistoryLimit)
	if errors.Is(err, fs.ErrNotExist) {
		return history, nil
	}
	if err != nil {
		return history, err
	}
	if err := json.Unmarshal(data, &history); err != nil {
		return stackFileHistory{}, errors.New("invalid stored stack history")
	}
	return history, nil
}

func setStackFileDates(root *os.Root, detail *stackDetailResponse) {
	if info, err := root.Stat("docker-compose.yml"); err == nil {
		detail.UpdatedAt = info.ModTime().Format(time.RFC3339)
	}
	if info, err := root.Stat(".env"); err == nil {
		detail.EnvUpdatedAt = info.ModTime().Format(time.RFC3339)
	}
}

func loadStackEditorDetail(root *os.Root, name string) (stackDetailResponse, error) {
	detail, err := loadStackDetailFromRoot(root, name)
	if err != nil {
		return detail, err
	}
	history, err := readStackHistory(root)
	if err != nil {
		return stackDetailResponse{}, err
	}
	detail.History = &history
	return detail, nil
}

func readStackVersion(root *os.Root, name string) (stackFileVersion, error) {
	data, err := readStackFile(root, name)
	if errors.Is(err, fs.ErrNotExist) {
		return stackFileVersion{}, nil
	}
	return stackFileVersion{Content: string(data), Present: err == nil}, err
}

// saveStackEditorFiles is called with the project reserved against other
// Contiwatch saves and actions. Publish history only after active files succeed.
func saveStackEditorFiles(root *os.Root, payload stackSaveRequest) (stackDetailResponse, error) {
	var result stackDetailResponse
	if err := root.Chmod(".", 0o700); err != nil {
		return result, err
	}
	if err := recoverStackSave(root); err != nil {
		return result, err
	}
	if len(payload.ComposeYml) > stackFileLimit || (payload.UseEnv && len(payload.Env) > stackFileLimit) {
		return result, errors.New("stack file exceeds the 4 MiB limit")
	}
	oldCompose, err := readStackVersion(root, "docker-compose.yml")
	if err != nil {
		return result, err
	}
	oldEnv, err := readStackVersion(root, ".env")
	if err != nil {
		return result, err
	}
	history, err := readStackHistory(root)
	if err != nil {
		return result, err
	}

	originalHistory := history
	compose := stackFileVersion{Content: payload.ComposeYml, Present: true}
	env := stackFileVersion{Present: payload.UseEnv}
	if payload.UseEnv {
		env.Content = payload.Env
	}
	if payload.KeepPreviousCompose != nil {
		history.KeepCompose = *payload.KeepPreviousCompose
	}
	if payload.KeepPreviousEnv != nil {
		history.KeepEnv = *payload.KeepPreviousEnv
	}
	if !history.KeepCompose {
		history.Compose = nil
	} else if oldCompose.Present && oldCompose != compose {
		history.Compose = &oldCompose
	}
	if !history.KeepEnv {
		history.Env = nil
	} else if oldCompose.Present && oldEnv != env {
		history.Env = &oldEnv
	}

	composeChanged := oldCompose != compose
	envChanged := oldEnv != env
	historyChanged := history != originalHistory
	if composeChanged || envChanged || historyChanged {
		if err := beginStackSave(root, composeChanged, envChanged, historyChanged); err != nil {
			return result, err
		}
	}
	if composeChanged {
		if err := writeStackSaveFile(root, "docker-compose.yml", []byte(compose.Content), true); err != nil {
			return result, errors.Join(err, recoverStackSave(root))
		}
	}
	if envChanged {
		if err := writeStackSaveFile(root, ".env", []byte(env.Content), env.Present); err != nil {
			return result, errors.Join(err, recoverStackSave(root))
		}
	}
	if historyChanged {
		if err := publishStackHistory(root, history); err != nil {
			return result, errors.Join(err, recoverStackSave(root))
		}
	}
	if composeChanged || envChanged || historyChanged {
		if err := finishStackSave(root); err != nil {
			return result, err
		}
	}
	result.History = &history
	result.ComposeYml, result.Env, result.HasEnv = compose.Content, env.Content, env.Present
	setStackFileDates(root, &result)
	return result, nil
}

func publishStackHistory(root *os.Root, history stackFileHistory) error {
	if !history.KeepCompose && !history.KeepEnv {
		return writeStackSaveFile(root, stackHistoryFile, nil, false)
	}
	data, err := json.Marshal(history)
	if err != nil {
		return err
	}
	if len(data) > stackHistoryLimit {
		return errors.New("stack history exceeds its storage limit")
	}
	return writeStackSaveFile(root, stackHistoryFile, data, true)
}
