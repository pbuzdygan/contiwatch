package server

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"testing"

	"contiwatch/internal/config"
)

func TestStackSaveCrashFixture(t *testing.T) {
	dir := os.Getenv("CONTIWATCH_TEST_STACK_CRASH_DIR")
	if dir == "" {
		t.Skip("subprocess fixture")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := beginStackSave(root, true, true, false); err != nil {
		t.Fatal(err)
	}
	if err := writeStackSaveFile(root, "docker-compose.yml", []byte("compose interrupted"), true); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(stackSaveTempFile, []byte("KEY=partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The production save would write .env next. Exit without running cleanup.
	os.Exit(23)
}

func TestInterruptedStackSaveIsRecoveredBeforeUse(t *testing.T) {
	for _, path := range []string{"editor", "local-down", "remote-up"} {
		t.Run(path, func(t *testing.T) {
			dir := t.TempDir()
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			original, err := saveStackEditorFiles(root, stackSaveRequest{
				ComposeYml: "compose saved", Env: "KEY=saved", UseEnv: true,
			})
			if err != nil {
				root.Close()
				t.Fatal(err)
			}
			root.Close()

			cmd := exec.Command(os.Args[0], "-test.run=^TestStackSaveCrashFixture$")
			cmd.Env = append(os.Environ(), "CONTIWATCH_TEST_STACK_CRASH_DIR="+dir)
			output, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 23 {
				t.Fatalf("interrupted save fixture failed: %v\n%s", err, output)
			}

			root, err = os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			info, err := root.Lstat(stackSaveJournalFile)
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("expected a private rollback record: %v", err)
			}
			mixed, err := readStackFile(root, "docker-compose.yml")
			if err != nil || string(mixed) != "compose interrupted" {
				t.Fatal("fixture did not leave the intended partial save")
			}
			if path == "editor" {
				if _, err := loadStackEditorDetail(root, "media"); err != nil {
					t.Fatal(err)
				}
			} else {
				s := &Server{}
				kind, action := "local", "down"
				if path == "remote-up" {
					kind, action = "remote", "up"
				}
				cfg := config.Config{RemoteServers: []config.RemoteServer{{Name: "nas", URL: "http://agent.invalid"}}}
				request := parsedStackActionRequest{
					serverType: kind, serverName: "nas",
					stackActionRequest: stackActionRequest{Name: "media", Action: action},
				}
				load := func(_, name string) (stackDetailResponse, error) {
					return loadStackDetailFromRoot(root, name)
				}
				list := func(string) ([]stackSummary, error) { return []stackSummary{{Name: "media"}}, nil }
				prepared, release, err := s.prepareStackAction(cfg, request, load, list)
				if err != nil {
					t.Fatal(err)
				}
				defer release()
				if kind == "remote" && (prepared.ComposeYml != original.ComposeYml || prepared.Env != original.Env || !prepared.UseEnv) {
					t.Fatal("remote task captured a mixed configuration")
				}
			}
			detail, err := loadStackDetailFromRoot(root, "media")
			if err != nil {
				t.Fatal(err)
			}
			if detail.ComposeYml != original.ComposeYml || detail.Env != original.Env || !detail.HasEnv ||
				detail.UpdatedAt != original.UpdatedAt || detail.EnvUpdatedAt != original.EnvUpdatedAt {
				t.Fatal("recovery did not restore the saved files and timestamps")
			}
			for _, name := range []string{stackSaveJournalFile, stackSaveTempFile} {
				if _, err := root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("temporary recovery file still exists: %s (%v)", name, err)
				}
			}
		})
	}
}

func TestStackSaveRecoveryRestoresMissingEnvAndPreviousHistory(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	on := true
	for _, compose := range []string{"compose previous", "compose saved"} {
		if _, err := saveStackEditorFiles(root, stackSaveRequest{ComposeYml: compose, KeepPreviousCompose: &on}); err != nil {
			t.Fatal(err)
		}
	}
	if err := beginStackSave(root, true, true, true); err != nil {
		t.Fatal(err)
	}
	if err := writeStackSaveFile(root, "docker-compose.yml", []byte("compose interrupted"), true); err != nil {
		t.Fatal(err)
	}
	if err := writeStackSaveFile(root, ".env", []byte("KEY=new"), true); err != nil {
		t.Fatal(err)
	}
	if err := publishStackHistory(root, stackFileHistory{}); err != nil {
		t.Fatal(err)
	}
	detail, err := loadStackEditorDetail(root, "media")
	if err != nil {
		t.Fatal(err)
	}
	if detail.HasEnv || detail.ComposeYml != "compose saved" ||
		detail.History.Compose == nil || detail.History.Compose.Content != "compose previous" {
		t.Fatal("recovery did not restore the originally absent .env and file history")
	}
}

func TestStackSaveRecoveryBlocksReadWhenRollbackCannotFinish(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := saveStackEditorFiles(root, stackSaveRequest{ComposeYml: "compose saved", Env: "KEY=saved", UseEnv: true}); err != nil {
		t.Fatal(err)
	}
	if err := beginStackSave(root, true, true, false); err != nil {
		t.Fatal(err)
	}
	if err := root.Remove(".env"); err != nil {
		t.Fatal(err)
	}
	if err := root.Mkdir(".env", 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := loadStackDetailFromRoot(root, "media"); err == nil {
		t.Fatal("must not return configuration when rollback fails")
	}
	if _, err := root.Stat(stackSaveJournalFile); err != nil {
		t.Fatalf("failed recovery must preserve its record: %v", err)
	}
	if err := root.Remove(".env"); err != nil {
		t.Fatal(err)
	}
	detail, err := loadStackDetailFromRoot(root, "media")
	if err != nil || detail.Env != "KEY=saved" {
		t.Fatalf("recovery should succeed after the obstruction is removed: %v", err)
	}
}

func TestInterruptedFirstStackSaveRemovesUncommittedFiles(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := beginStackSave(root, true, true, false); err != nil {
		t.Fatal(err)
	}
	if err := writeStackSaveFile(root, "docker-compose.yml", []byte("compose interrupted"), true); err != nil {
		t.Fatal(err)
	}
	if err := writeStackSaveFile(root, ".env", []byte("KEY=partial"), true); err != nil {
		t.Fatal(err)
	}
	if _, err := loadStackEditorDetail(root, "media"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("interrupted creation must leave no active stack: %v", err)
	}
	if _, err := root.Lstat(".env"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("interrupted creation must remove its uncommitted .env: %v", err)
	}
	detail, err := saveStackEditorFiles(root, stackSaveRequest{ComposeYml: "compose saved"})
	if err != nil || detail.HasEnv {
		t.Fatalf("retry should save a new stack without the interrupted .env: %v", err)
	}
}
