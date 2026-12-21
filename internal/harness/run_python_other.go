//go:build !windows

package harness

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// runPythonSandboxed isolates Python on Linux/macOS using bubblewrap (bwrap) when available,
// mounting only the session's workspace directory read-write and isolating the network namespace.
func (h *Harness) runPythonSandboxed(ctx context.Context, _ string, workDir, pyBin, code string) (string, error) {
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

	if bwrapPath, err := exec.LookPath("bwrap"); err == nil {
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

	// Fallback when bwrap is not installed: isolated mode (-I) with scrubbed environment.
	cmd := exec.CommandContext(ctx, pyBin, "-I", "-c", code)
	cmd.Dir = absWorkDir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"TEMP=" + absWorkDir,
		"TMP=" + absWorkDir,
		"HOME=" + absWorkDir,
		"PYTHONDONTWRITEBYTECODE=1",
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("python exited with error: %w\n%s", err, string(out))
	}
	return string(out), nil
}
