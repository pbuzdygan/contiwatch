package server

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"contiwatch/internal/config"
	"contiwatch/internal/dockerwatcher"
)

func TestStackSummariesUseComposeProjectName(t *testing.T) {
	stacks := []stackSummary{{Name: "Media"}, {Name: "-tools"}, {Name: "s-tools"}, {Name: "backup"}}
	containers := []dockerwatcher.ContainerInfo{
		{Stack: "media", State: "running"},
		{Stack: "s-tools", State: "running"},
	}
	for _, summary := range buildStackSummaries(stacks, containers) {
		switch summary.Name {
		case "Media":
			if summary.ContainersTotal != 1 || summary.ContainersRunning != 1 || summary.ProjectConflict != "" {
				t.Fatalf("uppercase stack did not match its project: %+v", summary)
			}
		case "-tools", "s-tools":
			if summary.Status != "project_conflict" || summary.ProjectConflict == "" || summary.ContainersTotal != 0 {
				t.Fatalf("colliding stack should not claim shared containers: %+v", summary)
			}
		case "backup":
			if summary.Status != "not_deployed" {
				t.Fatalf("unexpected backup status: %+v", summary)
			}
		}
	}
}

func TestManagedStackCreationRejectsConcurrentAliases(t *testing.T) {
	base := t.TempDir()
	list := func(server string) ([]stackSummary, error) {
		root, err := os.OpenRoot(filepath.Join(base, server))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		defer root.Close()
		return listStacksInRoot(root)
	}
	open := func(server, stack string, create bool) (*os.Root, error) {
		dir := filepath.Join(base, server, stack)
		if create {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return nil, err
			}
		}
		return os.OpenRoot(dir)
	}
	s := &Server{}
	type result struct {
		name string
		err  error
	}
	results := make(chan result, 2)
	save := func(server, name string) error {
		_, err := s.saveManagedStack("remote", server, stackSaveRequest{Name: name, ComposeYml: "services: {}"}, list, open)
		return err
	}
	for _, name := range []string{"Media", "media"} {
		go func() { results <- result{name, save("nas", name)} }()
	}
	first, second := <-results, <-results
	if first.err != nil {
		first, second = second, first
	}
	if first.err != nil || !errors.Is(second.err, errStackProjectConflict) {
		t.Fatalf("want exactly one created stack and one conflict, got %v and %v", first.err, second.err)
	}
	if _, err := os.Stat(filepath.Join(base, "nas", second.name)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("conflicting save must not create a stack directory, got %v", err)
	}
	if err := save("pi", second.name); err != nil {
		t.Fatalf("same Compose project should be allowed on a different server: %v", err)
	}
	_, err := s.saveManagedStack("remote", "nas", stackSaveRequest{
		Name: first.name, ComposeYml: "services: {replaced: {}}", CreateOnly: true,
	}, list, open)
	if !errors.Is(err, errStackAlreadyExists) {
		t.Fatalf("creating a stack with the exact existing name must fail, got %v", err)
	}
	root, err := open("nas", first.name, false)
	if err != nil {
		t.Fatal(err)
	}
	data, err := readStackFile(root, "docker-compose.yml")
	root.Close()
	if err != nil || string(data) != "services: {}" {
		t.Fatalf("duplicate creation did not preserve the original file: %v", err)
	}

	// Simulate aliases already stored before collision validation was added.
	root, err = open("nas", second.name, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateFileInRoot(root, "docker-compose.yml", []byte("services: {}")); err != nil {
		root.Close()
		t.Fatal(err)
	}
	root.Close()
	if err := save("nas", first.name); err != nil {
		t.Fatalf("existing files should still be editable: %v", err)
	}
	load := func(_, _ string) (stackDetailResponse, error) {
		t.Fatal("an ambiguous action must be rejected before reading its inputs")
		return stackDetailResponse{}, nil
	}
	for _, name := range []string{first.name, second.name} {
		for _, serverType := range []string{"local", "remote"} {
			payload := parsedStackActionRequest{
				stackActionRequest: stackActionRequest{Name: name, Action: "down"},
				serverType:         serverType, serverName: "nas",
			}
			if _, _, err := s.prepareStackAction(config.Config{}, payload, load, list); !errors.Is(err, errStackProjectConflict) {
				t.Fatalf("want an action conflict for %s/%s, got %v", serverType, name, err)
			}
		}
	}
}
