//go:build linux

package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/landlock-lsm/go-landlock/landlock"
	llsyscall "github.com/landlock-lsm/go-landlock/landlock/syscall"
)

// landlockAvailable probes the kernel for Landlock ABI support.
func landlockAvailable() bool {
	// Try to create a minimal Landlock ruleset; if the syscall succeeds, Landlock is available.
	attr := llsyscall.RulesetAttr{
		HandledAccessFS: llsyscall.AccessFSReadFile,
	}
	fd, err := llsyscall.LandlockCreateRuleset(&attr, 0)
	if err != nil {
		return false
	}
	// Close the fd — we were just probing.
	syscall.Close(fd)
	return true
}

// landlockConfig is the JSON structure passed from daemon to the helper subprocess.
type landlockConfig struct {
	WritablePaths []string `json:"writable_paths"`
	DeniedPaths   []string `json:"denied_paths"`
	ProjectDir    string   `json:"project_dir"`
	Command       string   `json:"command"`
	Args          []string `json:"args"`
}

// spawnWithLandlock creates a sandboxed exec.Cmd by re-invoking the daemon binary
// with --sandbox-exec, which applies Landlock restrictions then exec()s the target.
func spawnWithLandlock(policy SandboxPolicy, command string, args ...string) (*exec.Cmd, string, error) {
	cfg := landlockConfig{
		WritablePaths: append([]string{policy.ProjectDir}, policy.WritablePaths...),
		DeniedPaths:   policy.DeniedPaths,
		ProjectDir:    policy.ProjectDir,
		Command:       command,
		Args:          args,
	}

	cfgJSON, err := json.Marshal(cfg)
	if err != nil {
		return nil, "", fmt.Errorf("failed to marshal landlock config: %w", err)
	}

	// Write config to a temp file
	tmpFile, err := os.CreateTemp("", "watchfire-landlock-*.json")
	if err != nil {
		return nil, "", fmt.Errorf("failed to create landlock config file: %w", err)
	}
	if _, err := tmpFile.Write(cfgJSON); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpFile.Name())
		return nil, "", fmt.Errorf("failed to write landlock config: %w", err)
	}
	_ = tmpFile.Close()

	// Re-invoke the daemon binary with --sandbox-exec <config-path>
	daemonPath, err := os.Executable()
	if err != nil {
		_ = os.Remove(tmpFile.Name())
		return nil, "", fmt.Errorf("failed to resolve daemon path: %w", err)
	}

	cmd := exec.Command(daemonPath, "--sandbox-exec", tmpFile.Name())
	cmd.Dir = policy.ProjectDir
	cmd.Env = buildBaseEnv(policy)

	return cmd, tmpFile.Name(), nil
}

// RunLandlockHelper is the entry point called when the daemon detects --sandbox-exec.
// It reads the config, applies Landlock restrictions, then exec()s the target command.
// This function never returns on success (exec replaces the process).
func RunLandlockHelper(args []string) {
	if len(args) < 1 {
		fmt.Fprintf(os.Stderr, "watchfired --sandbox-exec: missing config path\n")
		os.Exit(1)
	}

	configPath := args[0]
	data, err := os.ReadFile(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "watchfired --sandbox-exec: failed to read config: %v\n", err)
		os.Exit(1)
	}

	// Clean up config file immediately
	_ = os.Remove(configPath)

	var cfg landlockConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		fmt.Fprintf(os.Stderr, "watchfired --sandbox-exec: failed to parse config: %v\n", err)
		os.Exit(1)
	}

	abi, _ := llsyscall.LandlockGetABIVersion()
	rules := readableExcept(cfg.DeniedPaths)

	// Read-write access to writable paths. Some are single files
	// (~/.claude.json), and the kernel refuses directory rights on a file,
	// which would lose the whole ruleset.
	for _, p := range cfg.WritablePaths {
		info, err := os.Stat(p)
		switch {
		case err != nil:
		case info.IsDir():
			rule := landlock.RWDirs(p)
			if abi >= 2 {
				// Allow moving files between directories. Asked of an older
				// kernel, this would drop the whole ruleset.
				rule = rule.WithRefer()
			}
			rules = append(rules, rule)
		default:
			rules = append(rules, landlock.RWFiles(p))
		}
	}

	// Standard device nodes must stay writable. "/" is read-only above, and
	// that covers /dev — but git opens /dev/null read-write at startup
	// (sanitize_stdfds) and exits with "could not open '/dev/null' for
	// reading and writing" when it cannot, so without this no agent could
	// run a single git command under Landlock. Shells and most tools write
	// to /dev/null and /dev/tty as a matter of course.
	var devFiles []string
	for _, p := range []string{"/dev/null", "/dev/zero", "/dev/full", "/dev/random", "/dev/urandom", "/dev/tty", "/dev/ptmx"} {
		if _, err := os.Stat(p); err == nil {
			devFiles = append(devFiles, p)
		}
	}
	if len(devFiles) > 0 {
		rules = append(rules, landlock.RWFiles(devFiles...).WithIoctlDev())
	}
	if _, err := os.Stat("/dev/pts"); err == nil {
		rules = append(rules, landlock.RWDirs("/dev/pts").WithIoctlDev())
	}

	// Apply Landlock restrictions
	// Use BestEffort to degrade gracefully on older ABI versions
	if err := landlock.V5.BestEffort().RestrictPaths(rules...); err != nil {
		// The user turned the sandbox on. Starting the agent without it
		// would look exactly like starting it inside.
		fmt.Fprintf(os.Stderr, "Watchfire could not set up the sandbox, so the agent was not started: %v\nChoose another sandbox, or turn it off, in Settings → Agents.\n", err)
		os.Exit(1)
	}

	// Resolve command path before exec
	cmdPath, err := exec.LookPath(cfg.Command)
	if err != nil {
		fmt.Fprintf(os.Stderr, "watchfired --sandbox-exec: command not found: %s\n", cfg.Command)
		os.Exit(1)
	}

	// exec() replaces this process with the target command
	argv := append([]string{cfg.Command}, cfg.Args...)
	if err := syscall.Exec(cmdPath, argv, os.Environ()); err != nil {
		fmt.Fprintf(os.Stderr, "watchfired --sandbox-exec: exec failed: %v\n", err)
		os.Exit(1)
	}
}

// readableExcept allows reading everything but the denied paths. Landlock can
// only allow, and a rule covers all that is below it, so the directories that
// lead to a denied path are allowed entry by entry instead. What is created
// next to those entries later is not readable; listing names always is.
func readableExcept(denied []string) []landlock.Rule {
	leadsToDenied, isDenied := map[string]bool{}, map[string]bool{}
	for _, d := range denied {
		real, err := filepath.EvalSymlinks(d)
		if err != nil {
			continue // not there, so there is nothing to protect
		}
		isDenied[real] = true
		for dir := filepath.Dir(real); !leadsToDenied[dir]; dir = filepath.Dir(dir) {
			leadsToDenied[dir] = true
		}
	}
	if len(isDenied) == 0 {
		return []landlock.Rule{landlock.RODirs("/")}
	}
	var dirs, files []string
	for dir := range leadsToDenied {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			path := filepath.Join(dir, e.Name())
			switch {
			case isDenied[path], leadsToDenied[path]:
			case e.Type()&os.ModeSymlink != 0:
				// A link is allowed where it leads; a rule here would
				// open a denied path that it points to.
			case e.IsDir():
				dirs = append(dirs, path)
			default:
				files = append(files, path)
			}
		}
	}
	return []landlock.Rule{
		landlock.PathAccess(llsyscall.AccessFSReadDir, "/"),
		landlock.RODirs(dirs...).IgnoreIfMissing(),
		landlock.ROFiles(files...).IgnoreIfMissing(),
	}
}
