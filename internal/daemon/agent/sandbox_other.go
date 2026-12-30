//go:build !darwin && !linux

package agent

import (
	"errors"
	"os/exec"
)

// platformDefaults returns empty defaults for unsupported platforms.
func platformDefaults(homeDir string) PlatformDefaults {
	return PlatformDefaults{}
}

// deniedProjectRoots returns nothing on unsupported platforms — there
// is no sandbox there, so no root makes a project unable to function.
func deniedProjectRoots(homeDir string) []DeniedRoot {
	return nil
}

func platformSandboxMissing() string {
	return "Watchfire has no sandbox for this operating system"
}

func spawnSandboxedPlatform(SandboxPolicy, string, ...string) (*exec.Cmd, string, error) {
	return nil, "", errors.New(platformSandboxMissing())
}

func spawnSandboxedWithBackend(_ string, policy SandboxPolicy, command string, args ...string) (*exec.Cmd, string, error) {
	return spawnSandboxedPlatform(policy, command, args...)
}
