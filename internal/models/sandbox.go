package models

import (
	"fmt"
	"strings"
)

// Sandbox setting values (v11.1).
//
// The global default (settings.yaml → defaults.default_sandbox) says whether
// agents run sandboxed: "none" (no sandbox — the default since v12) or "auto"
// (sandboxed with the platform's backend). A specific backend ("seatbelt",
// "landlock", "bwrap") is also accepted.
//
// A project's `sandbox` field overrides it:
//   - "auto" or empty — follow the global default. Every project created
//     before v11.1 stores "auto", so a global "none" applies to them.
//   - "on"            — always sandboxed (platform backend), whatever the
//     global default says.
//   - "none"          — never sandboxed.
//   - a backend name  — always sandboxed with that backend.
//
// Legacy spellings are normalized: "off" → "none" (the TUI wrote it before
// v11.1, and the daemon did not recognize it), "sandbox-exec" → follow the
// global default (it was skipped the same way before v11.1).
const (
	SandboxSettingAuto = "auto" // project: follow global; global: sandboxed
	SandboxSettingOn   = "on"   // project only: always sandboxed
	SandboxSettingNone = "none" // no sandbox
)

var sandboxBackends = map[string]bool{"seatbelt": true, "landlock": true, "bwrap": true}

// NormalizeGlobalSandbox maps a global default value onto the backend the
// agent manager understands ("auto", "none" or a backend name). Returns ""
// for an unset value.
func NormalizeGlobalSandbox(v string) string {
	switch s := strings.ToLower(strings.TrimSpace(v)); s {
	case "":
		return ""
	case "auto", "on", "true", "enabled", "sandbox-exec":
		return SandboxSettingAuto
	case "none", "off", "false", "disabled":
		return SandboxSettingNone
	default:
		return s
	}
}

// NormalizeProjectSandbox maps a project value onto the backend it forces,
// or "" when the project follows the global default.
func NormalizeProjectSandbox(v string) string {
	switch s := strings.ToLower(strings.TrimSpace(v)); s {
	case "", "auto", "inherit", "default", "global", "sandbox-exec":
		return ""
	case "on", "true", "enabled":
		return SandboxSettingAuto
	default:
		return NormalizeGlobalSandbox(s)
	}
}

// ResolveSandbox picks the sandbox backend for one agent start.
// Priority: per-run override (--sandbox / --no-sandbox) > project override >
// global default > no sandbox. The sandbox is something the user turns on.
func ResolveSandbox(override, project, global string) string {
	if o := NormalizeGlobalSandbox(override); o != "" {
		return o
	}
	if p := NormalizeProjectSandbox(project); p != "" {
		return p
	}
	if g := NormalizeGlobalSandbox(global); g != "" {
		return g
	}
	return SandboxSettingNone
}

// SandboxEnabled reports whether a resolved backend runs the agent sandboxed.
func SandboxEnabled(resolved string) bool {
	r := NormalizeGlobalSandbox(resolved)
	return r != "" && r != SandboxSettingNone
}

// ValidateGlobalSandbox rejects a global default the daemon cannot honor.
func ValidateGlobalSandbox(v string) error {
	s := NormalizeGlobalSandbox(v)
	if s == "" || s == SandboxSettingAuto || s == SandboxSettingNone || sandboxBackends[s] {
		return nil
	}
	return fmt.Errorf("invalid sandbox %q (want auto, none, seatbelt, landlock or bwrap)", v)
}

// ValidateProjectSandbox rejects a project value the daemon cannot honor.
func ValidateProjectSandbox(v string) error {
	if NormalizeProjectSandbox(v) == "" {
		return nil
	}
	if err := ValidateGlobalSandbox(v); err != nil {
		return fmt.Errorf("invalid sandbox %q (want auto, on, none, seatbelt, landlock or bwrap)", v)
	}
	return nil
}

// CanonicalProjectSandbox is the value stored in project.yaml for v:
// "auto" (follow global), "on", "none" or a backend name.
func CanonicalProjectSandbox(v string) string {
	switch p := NormalizeProjectSandbox(v); p {
	case "":
		return SandboxSettingAuto
	case SandboxSettingAuto:
		return SandboxSettingOn
	default:
		return p
	}
}
