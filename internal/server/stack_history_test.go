package server

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
)

func TestStackHistoryTracksEachChangedFileIndependently(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	save := func(payload stackSaveRequest) stackFileHistory {
		t.Helper()
		detail, err := saveStackEditorFiles(root, payload)
		if err != nil {
			t.Fatal(err)
		}
		return *detail.History
	}
	initial := stackSaveRequest{ComposeYml: "compose A", Env: "KEY=A", UseEnv: true}
	if history := save(initial); history.KeepCompose || history.KeepEnv || history.Compose != nil || history.Env != nil {
		t.Fatal("history must be off by default")
	}
	if _, err := root.Stat(stackHistoryFile); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("disabled history should have no file, got %v", err)
	}

	on := true
	save(stackSaveRequest{ComposeYml: "compose B", Env: "KEY=A", UseEnv: true, KeepPreviousCompose: &on})
	history := save(stackSaveRequest{ComposeYml: "compose B", Env: "KEY=B", UseEnv: true, KeepPreviousEnv: &on})
	if history.Compose == nil || history.Compose.Content != "compose A" || history.Env == nil || history.Env.Content != "KEY=A" {
		t.Fatalf("unexpected previous files: %+v", history)
	}
	history = save(stackSaveRequest{ComposeYml: "compose C", UseEnv: false})
	if history.Compose == nil || history.Compose.Content != "compose B" || history.Env == nil || history.Env.Content != "KEY=B" {
		t.Fatal("expected previous Compose and deleted environment file")
	}
	history = save(stackSaveRequest{ComposeYml: "compose C", Env: history.Env.Content, UseEnv: history.Env.Present})
	if history.Env == nil || history.Env.Present || history.Env.Content != "" {
		t.Fatal("recreating .env should retain absence as the previous version")
	}

	off := false
	history = save(stackSaveRequest{ComposeYml: "compose C", Env: "KEY=B", UseEnv: true, KeepPreviousEnv: &off})
	if history.Env != nil || history.Compose == nil || history.Compose.Content != "compose B" {
		t.Fatal("disabling .env history should remove only its previous copy")
	}
	stored, err := readStackHistory(root)
	if err != nil || stored.KeepEnv || stored.Env != nil {
		t.Fatalf("disabled history should be absent on disk: %v", err)
	}
	info, err := root.Stat(stackHistoryFile)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("history must use private file permissions: %v", err)
	}
	save(stackSaveRequest{ComposeYml: "compose C", Env: "KEY=B", UseEnv: true, KeepPreviousCompose: &off})
	if _, err := root.Stat(stackHistoryFile); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("turning off both options should remove storage, got %v", err)
	}
}

func TestFailedStackSaveKeepsPreviousVersion(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	on := true
	_, err = saveStackEditorFiles(root, stackSaveRequest{ComposeYml: "compose A", KeepPreviousCompose: &on})
	if err != nil {
		t.Fatal(err)
	}
	_, err = saveStackEditorFiles(root, stackSaveRequest{ComposeYml: "compose B"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = saveStackEditorFiles(root, stackSaveRequest{ComposeYml: "compose C", Env: strings.Repeat("x", stackFileLimit+1), UseEnv: true})
	if err == nil {
		t.Fatal("expected environment write failure")
	}
	detail, err := loadStackEditorDetail(root, "app")
	if err != nil {
		t.Fatal(err)
	}
	if detail.ComposeYml != "compose B" || detail.History.Compose == nil || detail.History.Compose.Content != "compose A" {
		t.Fatal("failed save changed the saved Compose or its previous version")
	}
}
