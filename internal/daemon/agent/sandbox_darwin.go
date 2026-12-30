//go:build darwin

package agent

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// protectedUserDirs lists macOS directories that are denied by default to prevent TCC prompts.
// A deny rule is skipped if the project directory is inside that protected directory.
// This slice also feeds deniedProjectRoots (the sandbox preflight check) —
// keep it as the single source of truth for the privacy deny list.
var protectedUserDirs = []string{"Desktop", "Documents", "Downloads", "Music", "Movies", "Pictures"}

// deniedProjectRoots returns the roots a project cannot live under on macOS,
// derived from the exact slices GenerateProfile renders (protectedUserDirs +
// credentialDenyDirs) so preflight and policy cannot drift. Even though
// GenerateProfile skips the privacy deny rule when the project sits inside
// one of those folders, macOS TCC still blocks background (daemon-spawned)
// processes from reading them, so a project there cannot function — the
// preflight refuses it with a clear message instead (issue #17).
func deniedProjectRoots(homeDir string) []DeniedRoot {
	roots := make([]DeniedRoot, 0, len(protectedUserDirs)+len(credentialDenyDirs))
	for _, dir := range protectedUserDirs {
		roots = append(roots, DeniedRoot{
			Path:    filepath.Join(homeDir, dir),
			Display: "~/" + dir,
			Reason:  "a macOS privacy-protected folder",
		})
	}
	for _, dir := range credentialDenyDirs {
		roots = append(roots, DeniedRoot{
			Path:    filepath.Join(homeDir, dir),
			Display: "~/" + dir,
			Reason:  "a credential folder the sandbox always denies",
		})
	}
	return roots
}

// GenerateProfile generates a macOS sandbox-exec profile for the given policy.
// Agent-specific writable paths are read from policy.Extras.
func GenerateProfile(policy SandboxPolicy) string {
	var sb strings.Builder

	homeDir := policy.HomeDir
	projectDir := policy.ProjectDir

	// The version declaration must come FIRST: sandbox-exec parses the
	// profile against it, and any directive above it — (trace …) included
	// — dies with "unbound variable: trace". Emitting trace first made
	// WATCHFIRE_SANDBOX_TRACE=1 kill every sandboxed agent at spawn
	// (observed: the agent exits instantly, clients see isRunning=false
	// and auto-start chat again, and the project log fills with
	// start/exit pairs).
	sb.WriteString("(version 1)\n")
	if policy.Trace {
		sb.WriteString("(trace \"/tmp/watchfire-sandbox-trace.sb\")\n")
	}
	sb.WriteString("(deny default)\n\n")
	sb.WriteString("; READ ACCESS - Allow all, deny sensitive\n")
	sb.WriteString("(allow file-read* (subpath \"/\"))\n\n")

	// DENY sensitive credential paths
	sb.WriteString("; DENY sensitive credential paths\n")
	for _, dir := range credentialDenyDirs {
		fmt.Fprintf(&sb, "(deny file-read* (subpath %q))\n", filepath.Join(homeDir, dir))
	}
	for _, file := range credentialDenyFiles {
		fmt.Fprintf(&sb, "(deny file-read* (literal %q))\n", filepath.Join(homeDir, file))
	}
	sb.WriteString("\n")

	// DENY protected user folders (skip if project is inside the folder)
	sb.WriteString("; DENY protected user folders (prevents TCC prompts)\n")
	for _, dir := range protectedUserDirs {
		protectedPath := filepath.Join(homeDir, dir)
		if strings.HasPrefix(projectDir, protectedPath+"/") || projectDir == protectedPath {
			fmt.Fprintf(&sb, "; (deny skipped for %s — project is inside it)\n", dir)
			continue
		}
		fmt.Fprintf(&sb, "(deny file-read* (subpath %q))\n", protectedPath)
	}
	sb.WriteString("; NOTE: Keychains allowed - required for agent auth\n\n")

	// WRITE ACCESS - Project + agent extras + caches + temp
	sb.WriteString("; WRITE ACCESS - Project + agent extras + caches + temp\n")
	fmt.Fprintf(&sb, "(allow file-write* (subpath %q))\n", projectDir)
	for _, p := range policy.Extras.WritableSubpaths {
		fmt.Fprintf(&sb, "(allow file-write* (subpath %q))\n", p)
	}
	for _, p := range policy.Extras.WritableLiterals {
		fmt.Fprintf(&sb, "(allow file-write* (literal %q))\n", p)
	}
	for _, p := range policy.Extras.CachePatterns {
		fmt.Fprintf(&sb, "(allow file-write* (subpath %q))\n", p)
	}
	sb.WriteString("(allow file-write* (subpath \"/tmp\"))\n")
	sb.WriteString("(allow file-write* (subpath \"/private/tmp\"))\n")
	sb.WriteString("(allow file-write* (subpath \"/var/folders\"))\n")
	sb.WriteString("(allow file-write* (subpath \"/private/var/folders\"))\n\n")

	// PACKAGE MANAGER CACHES
	sb.WriteString("; PACKAGE MANAGER CACHES\n")
	for _, dir := range []string{".npm", ".yarn", ".pnpm-store", ".cache", ".local/share/pnpm"} {
		fmt.Fprintf(&sb, "(allow file-write* (subpath %q))\n", filepath.Join(homeDir, dir))
	}
	fmt.Fprintf(&sb, "(allow file-write* (subpath %q))\n", filepath.Join(homeDir, "Library", "Caches", "npm"))
	fmt.Fprintf(&sb, "(allow file-write* (subpath %q))\n", filepath.Join(homeDir, "Library", "Caches", "yarn"))
	sb.WriteString("\n")

	// CLI TOOL CONFIG
	sb.WriteString("; CLI TOOL CONFIG (Vercel, Firebase, gcloud, etc.)\n")
	fmt.Fprintf(&sb, "(allow file-write* (subpath %q))\n\n", filepath.Join(homeDir, "Library", "Application Support"))

	// KEYCHAIN - Agent auth token persistence
	// Agents like Claude Code persist their refreshed OAuth token in the
	// login keychain. This must be the CONTAINING DIRECTORY, not the
	// keychain files themselves: the keychain is replaced atomically —
	// a temp file is created alongside it (e.g.
	// "login.keychain-db.sb-4810af1f-Liaa4c") and renamed over the DB —
	// and creating that temp file needs write permission on the
	// directory. With only the db files allowed, the write failed with
	// "SecKeychainItemCreateFromContent: UNIX[Operation not permitted]"
	// (verified by probe under this exact profile).
	//
	// The symptom was brutal precisely because nothing errored where the
	// user could see it: /login completed the OAuth exchange and printed
	// "Login successful", but the refreshed token had nowhere to land, so
	// the very next request re-read the old revoked token and answered
	// "API Error: 401 OAuth access token has been revoked" — the session
	// stuck in a login loop, and the header fell back from "Claude Max"
	// to "API Usage Billing". Confirmed in Claude's own transcript:
	// local_command "/login" → "Login successful" at 09:16:20.175Z, then
	// a 401 at 09:16:22.354Z, same session, two seconds apart.
	//
	// This is deliberately wider than the previous file literals. Reads
	// of this tree were already permitted (file-read* on "/"), and
	// per-item SecItem ACLs still gate individual secrets, so the
	// practical delta is that an agent can add/modify keychain items —
	// which is exactly what it must do to stay signed in.
	sb.WriteString("; KEYCHAIN - Agent auth token persistence\n")
	fmt.Fprintf(&sb, "(allow file-write* (subpath %q))\n\n", filepath.Join(homeDir, "Library", "Keychains"))

	// DEV TOOL CACHES
	sb.WriteString("; DEV TOOL CACHES\n")
	for _, dir := range []string{".cargo", "go", ".rustup"} {
		fmt.Fprintf(&sb, "(allow file-write* (subpath %q))\n", filepath.Join(homeDir, dir))
	}
	sb.WriteString("\n")

	// PROTECTED - Block writes even in project
	sb.WriteString("; PROTECTED - Block writes even in project\n")
	sb.WriteString("(deny file-write* (regex #\"/\\.env($|[^/]*)\"))\n")
	fmt.Fprintf(&sb, "(deny file-write* (subpath %q))\n\n", filepath.Join(projectDir, ".git", "hooks"))

	// NETWORK, DEVICES, PROCESS, IPC
	sb.WriteString("; NETWORK, DEVICES, PROCESS, IPC\n")
	sb.WriteString("(allow network*)\n")
	sb.WriteString("(allow file-read* (subpath \"/dev\"))\n")
	sb.WriteString("(allow file-write* (subpath \"/dev\"))\n")
	sb.WriteString("(allow process-exec*)\n")
	sb.WriteString("(allow process-fork)\n")
	sb.WriteString("(allow process-info*)\n")
	sb.WriteString("(allow signal)\n")
	sb.WriteString("(allow mach*)\n")
	sb.WriteString("(allow sysctl*)\n")
	sb.WriteString("(allow ipc*)\n")
	sb.WriteString("(allow file-ioctl)\n")

	return sb.String()
}

// platformDefaults returns macOS-specific path additions.
// projectDir is used to avoid denying access to protected dirs that contain the project.
func platformDefaults(homeDir string) PlatformDefaults {
	return PlatformDefaults{
		ExtraWritable: []string{
			"/private/tmp",
			"/var/folders",
			"/private/var/folders",
			filepath.Join(homeDir, "Library", "Caches", "npm"),
			filepath.Join(homeDir, "Library", "Caches", "yarn"),
			filepath.Join(homeDir, "Library", "Application Support"),
		},
		ExtraDenied: joinAll(homeDir, protectedUserDirs),
	}
}

func platformSandboxMissing() string {
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		return "sandbox-exec was not found on this Mac"
	}
	return ""
}

// spawnSandboxedPlatform creates a sandboxed exec.Cmd using macOS sandbox-exec.
func spawnSandboxedPlatform(policy SandboxPolicy, command string, args ...string) (*exec.Cmd, string, error) {
	profile := GenerateProfile(policy)

	tmpFile, err := os.CreateTemp("", "watchfire-sandbox-*.sb")
	if err != nil {
		return nil, "", fmt.Errorf("failed to create sandbox profile: %w", err)
	}
	if _, err := tmpFile.WriteString(profile); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpFile.Name())
		return nil, "", fmt.Errorf("failed to write sandbox profile: %w", err)
	}
	_ = tmpFile.Close()

	sandboxArgs := []string{"-f", tmpFile.Name(), command}
	sandboxArgs = append(sandboxArgs, args...)
	cmd := exec.Command("sandbox-exec", sandboxArgs...)

	cmd.Dir = policy.ProjectDir
	env := buildBaseEnv(policy)

	path := os.Getenv("PATH")
	homeDir := policy.HomeDir
	for _, p := range []string{
		filepath.Join(homeDir, ".local", "bin"),
		"/opt/homebrew/bin",
		"/usr/local/bin",
	} {
		if !strings.Contains(path, p) {
			path = p + ":" + path
		}
	}
	env = setEnv(env, "PATH", path)
	cmd.Env = env

	return cmd, tmpFile.Name(), nil
}

// spawnSandboxedWithBackend routes to the requested backend on macOS.
func spawnSandboxedWithBackend(sandboxBackend string, policy SandboxPolicy, command string, args ...string) (*exec.Cmd, string, error) {
	switch sandboxBackend {
	case SandboxSeatbelt:
		return spawnSandboxedPlatform(policy, command, args...)
	default:
		log.Printf("[sandbox] Backend %q not available on macOS, falling back to seatbelt", sandboxBackend)
		return spawnSandboxedPlatform(policy, command, args...)
	}
}
