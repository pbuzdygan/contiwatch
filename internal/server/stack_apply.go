package server

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
)

func appliesStackConfiguration(action string) bool {
	return action == "up" || action == "redeploy"
}

const stackFileDigestsSize = 2 * sha256.Size

type stackFileDigests [stackFileDigestsSize]byte

type stackFileApplyStatus struct {
	Compose string `json:"compose"`
	Env     string `json:"env"`
}

func stackConfigurationFileDigests(detail stackDetailResponse) stackFileDigests {
	compose := sha256.Sum256([]byte(detail.ComposeYml))
	env := sha256.Sum256(nil)
	if detail.HasEnv {
		// A present empty .env must have a different digest from an absent file.
		env = sha256.Sum256([]byte("\x01" + detail.Env))
	}
	var digests stackFileDigests
	copy(digests[:sha256.Size], compose[:])
	copy(digests[sha256.Size:], env[:])
	return digests
}

func stackConfigurationDigest(compose, env string, hasEnv bool) [sha256.Size]byte {
	h := sha256.New()
	fmt.Fprintf(h, "%d:%s:%t:", len(compose), compose, hasEnv)
	if hasEnv {
		fmt.Fprint(h, env)
	}
	return [sha256.Size]byte(h.Sum(nil))
}

func stackAppliedFile(serverType string) string {
	return ".contiwatch-applied-" + serverType
}

func setStackApplyStatus(root *os.Root, serverType string, detail *stackDetailResponse) {
	detail.ApplyStatus = "unknown"
	detail.FileApplyStatus = stackFileApplyStatus{Compose: "unknown", Env: "unknown"}
	applied, err := readPrivateStackFile(root, stackAppliedFile(serverType), stackFileDigestsSize)
	if err != nil {
		return
	}
	switch len(applied) {
	case sha256.Size:
		// The original marker can identify individual matches only when both files match.
		current := stackConfigurationDigest(detail.ComposeYml, detail.Env, detail.HasEnv)
		detail.ApplyStatus = compareStackFileDigests(applied, current[:])
		if detail.ApplyStatus == "applied" {
			detail.FileApplyStatus = stackFileApplyStatus{Compose: "applied", Env: "applied"}
		}
	case stackFileDigestsSize:
		current := stackConfigurationFileDigests(*detail)
		detail.ApplyStatus = compareStackFileDigests(applied, current[:])
		detail.FileApplyStatus = stackFileApplyStatus{
			Compose: compareStackFileDigests(applied[:sha256.Size], current[:sha256.Size]),
			Env:     compareStackFileDigests(applied[sha256.Size:], current[sha256.Size:]),
		}
	}
}

func compareStackFileDigests(applied, current []byte) string {
	if bytes.Equal(applied, current) {
		return "applied"
	}
	return "pending"
}

func recordStackApplication(payload parsedStackActionRequest) error {
	root, err := openStackRoot(payload.storedServerName(), payload.Name, false)
	if err != nil {
		return err
	}
	defer root.Close()
	return writePrivateFileInRoot(root, stackAppliedFile(payload.serverType), payload.applyDigests[:])
}
