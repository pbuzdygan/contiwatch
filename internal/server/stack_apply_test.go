package server

import (
	"os"
	"testing"
)

func TestStackApplyStatusTracksLastAppliedFiles(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	save := func(payload stackSaveRequest) stackDetailResponse {
		t.Helper()
		detail, err := saveStackEditorFiles(root, payload)
		if err != nil {
			t.Fatal(err)
		}
		return detail
	}
	check := func(serverType, aggregate, compose, env string) {
		t.Helper()
		detail, err := loadStackEditorDetail(root, "app")
		if err != nil {
			t.Fatal(err)
		}
		setStackApplyStatus(root, serverType, &detail)
		want := stackFileApplyStatus{Compose: compose, Env: env}
		if detail.ApplyStatus != aggregate || detail.FileApplyStatus != want {
			t.Fatalf("apply status = %q and %+v, want %q and %+v", detail.ApplyStatus, detail.FileApplyStatus, aggregate, want)
		}
	}
	record := func(digests []byte) {
		t.Helper()
		if err := writePrivateFileInRoot(root, stackAppliedFile("remote"), digests); err != nil {
			t.Fatal(err)
		}
	}

	initial := stackSaveRequest{ComposeYml: "services: {}", UseEnv: true}
	first := save(initial)
	check("remote", "unknown", "unknown", "unknown")
	inFlight := stackConfigurationFileDigests(first)

	legacy := stackConfigurationDigest(first.ComposeYml, first.Env, first.HasEnv)
	record(legacy[:])
	check("remote", "applied", "applied", "applied")

	newer := initial
	newer.UseEnv = false
	next := save(newer)
	check("remote", "pending", "unknown", "unknown")
	record(inFlight[:])
	check("remote", "pending", "applied", "pending")
	check("local", "unknown", "unknown", "unknown")

	nextDigests := stackConfigurationFileDigests(next)
	record(nextDigests[:])
	check("remote", "applied", "applied", "applied")
	on := true
	newer.KeepPreviousCompose = &on
	save(newer)
	check("remote", "applied", "applied", "applied")
	newer.ComposeYml += "\n# edit"
	save(newer)
	check("remote", "pending", "pending", "applied")

	if err := writePrivateFileInRoot(root, stackAppliedFile("remote"), []byte("truncated")); err != nil {
		t.Fatal(err)
	}
	check("remote", "unknown", "unknown", "unknown")
}
