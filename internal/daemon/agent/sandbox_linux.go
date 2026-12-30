//go:build linux

package agent

import (
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
)

// platformDefaults returns Linux-specific path additions.
func platformDefaults(homeDir string) PlatformDefaults {
	return PlatformDefaults{
		// Linux doesn't need the macOS Library paths, but no extra denied either
	}
}

// deniedProjectRoots returns the roots a project cannot live under on Linux
// — only the credential dirs (derived from the same credentialDenyDirs slice
// DefaultPolicy renders into DeniedPaths, so preflight and policy cannot
// drift). The macOS privacy folders are not denied on Linux.
func deniedProjectRoots(homeDir string) []DeniedRoot {
	roots := make([]DeniedRoot, 0, len(credentialDenyDirs))
	for _, dir := range credentialDenyDirs {
		roots = append(roots, DeniedRoot{
			Path:    filepath.Join(homeDir, dir),
			Display: "~/" + dir,
			Reason:  "a credential folder the sandbox always denies",
		})
	}
	return roots
}

func platformSandboxMissing() string {
	if landlockAvailable() {
		return ""
	}
	if _, err := exec.LookPath("bwrap"); err == nil {
		return ""
	}
	return "this system has none: install bubblewrap, or use a kernel with Landlock (5.13 or later)"
}

// spawnSandboxedPlatform tries Landlock, then bwrap.
func spawnSandboxedPlatform(policy SandboxPolicy, command string, args ...string) (*exec.Cmd, string, error) {
	// 1. Try Landlock (kernel 5.13+)
	if landlockAvailable() {
		log.Println("[sandbox] Using Landlock (kernel LSM)")
		return spawnWithLandlock(policy, command, args...)
	}

	// 2. Try bubblewrap
	if bwrapPath, err := exec.LookPath("bwrap"); err == nil {
		log.Println("[sandbox] Using bubblewrap (bwrap)")
		return spawnWithBwrap(bwrapPath, policy, command, args...)
	}

	return nil, "", errors.New(platformSandboxMissing())
}

// spawnWithBwrap creates a sandboxed exec.Cmd using bubblewrap.
func spawnWithBwrap(bwrapPath string, policy SandboxPolicy, command string, args ...string) (*exec.Cmd, string, error) {
	// Create the directories that will be mounted: bwrap cannot, once
	// --ro-bind / / has made the filesystem read-only. Only directories that
	// the agent writes to: a missing ~/.npmrc or ~/.claude.json is a file, and
	// a directory in its place would break the program that it belongs to.
	files := map[string]bool{}
	for _, p := range policy.Extras.WritableLiterals {
		files[p] = true
	}
	for _, d := range append([]string{policy.ProjectDir}, policy.WritablePaths...) {
		if !files[d] {
			_ = os.MkdirAll(d, 0o755)
		}
	}

	bwrapArgs := []string{
		// Base: read-only bind of the entire root filesystem.
		"--ro-bind", "/", "/",
		// Overlay special filesystems.
		"--dev", "/dev",
		"--proc", "/proc",
		"--tmpfs", "/tmp",
	}

	// Hide credential directories (replace with empty tmpfs).
	for _, denied := range policy.DeniedPaths {
		// Only use --tmpfs for directories; files use --ro-bind /dev/null
		info, err := os.Stat(denied)
		if err == nil && info.IsDir() {
			bwrapArgs = append(bwrapArgs, "--tmpfs", denied)
		} else if err == nil {
			bwrapArgs = append(bwrapArgs, "--ro-bind", "/dev/null", denied)
		}
		// If path doesn't exist, skip — it's already hidden by ro-bind
	}

	// Writable: project directory.
	bwrapArgs = append(bwrapArgs, "--bind", policy.ProjectDir, policy.ProjectDir)

	// Writable: agent extras, package manager caches, dev tool caches.
	for _, writable := range policy.WritablePaths {
		if writable == "/tmp" {
			continue // Already handled above with --tmpfs
		}
		bwrapArgs = append(bwrapArgs, "--bind-try", writable, writable)
	}

	// Network access + safety.
	bwrapArgs = append(bwrapArgs,
		"--share-net",
		"--die-with-parent",
		"--new-session",
		"--chdir", policy.ProjectDir,
		"--",
		command,
	)
	bwrapArgs = append(bwrapArgs, args...)

	cmd := exec.Command(bwrapPath, bwrapArgs...)
	cmd.Dir = policy.ProjectDir
	cmd.Env = buildBaseEnv(policy)

	return cmd, "", nil // No temp file cleanup needed for bwrap
}

// spawnSandboxedWithBackend routes to the requested backend on Linux.
func spawnSandboxedWithBackend(sandboxBackend string, policy SandboxPolicy, command string, args ...string) (*exec.Cmd, string, error) {
	switch sandboxBackend {
	case SandboxLandlock:
		if landlockAvailable() {
			return spawnWithLandlock(policy, command, args...)
		}
		log.Printf("[sandbox] Landlock not available on this kernel, falling back to auto")
		return spawnSandboxedPlatform(policy, command, args...)
	case SandboxBwrap:
		if bwrapPath, err := exec.LookPath("bwrap"); err == nil {
			return spawnWithBwrap(bwrapPath, policy, command, args...)
		}
		log.Printf("[sandbox] bwrap not found, falling back to auto")
		return spawnSandboxedPlatform(policy, command, args...)
	case SandboxSeatbelt:
		log.Printf("[sandbox] Seatbelt not available on Linux, falling back to auto")
		return spawnSandboxedPlatform(policy, command, args...)
	default:
		return spawnSandboxedPlatform(policy, command, args...)
	}
}
