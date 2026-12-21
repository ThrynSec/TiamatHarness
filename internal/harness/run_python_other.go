//go:build !windows

package harness

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"path/filepath"
	"strings"
)

// lookPath is a package-level seam for deterministic fail-closed regression tests.
var lookPath = exec.LookPath

// runPythonSandboxed isolates Python on Linux/macOS using bubblewrap (bwrap),
// mounting only the session's workspace directory read-write and isolating the network namespace.
// F-01: Fails closed if bwrap is unavailable — never falls back to unsandboxed host execution.
func (h *Harness) runPythonSandboxed(ctx context.Context, botID string, workDir, pyBin, code string) (string, error) {
	absWorkDir, err := filepath.Abs(workDir)
	if err != nil {
		return "", err
	}
	if h.workspacesDir != "" {
		wsParent := filepath.Dir(filepath.Clean(h.workspacesDir))
		if absWorkDir == wsParent || absWorkDir == filepath.Clean(h.workspacesDir) || strings.HasPrefix(wsParent, absWorkDir+string(filepath.Separator)) {
			return "", fmt.Errorf("refusing to run python in protected harness directory %q", absWorkDir)
		}
	}

	bwrapPath, err := lookPath("bwrap")
	if err != nil {
		log.Printf("[security] run_python blocked (bot=%s): bubblewrap (bwrap) not found in PATH", botID)
		return "", fmt.Errorf("sandbox unavailable: bubblewrap (bwrap) is required to run python safely on non-Windows hosts; refusing unsandboxed execution")
	}

	log.Printf("[sandbox] run_python bot=%s mode=bubblewrap", botID)
	args := []string{
		"--die-with-parent",
		"--unshare-all",
		"--ro-bind", "/usr", "/usr",
		"--ro-bind-try", "/lib", "/lib",
		"--ro-bind-try", "/lib64", "/lib64",
		"--ro-bind-try", "/bin", "/bin",
		"--ro-bind-try", "/etc/alternatives", "/etc/alternatives",
		"--proc", "/proc",
		"--dev", "/dev",
		"--tmpfs", "/tmp",
		"--bind", absWorkDir, "/workspace",
		"--chdir", "/workspace",
		"--clearenv",
		"--setenv", "PATH", "/usr/bin:/bin",
		"--setenv", "HOME", "/workspace",
		"--setenv", "TMPDIR", "/tmp",
		"--setenv", "PYTHONDONTWRITEBYTECODE", "1",
		pyBin, "-I", "-c", code,
	}
	cmd := exec.CommandContext(ctx, bwrapPath, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("python exited with error: %w\n%s", err, string(out))
	}
	return string(out), nil
}
