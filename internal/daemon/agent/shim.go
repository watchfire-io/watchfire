package agent

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// npm puts a .cmd script on PATH for each program it installs on Windows. Such
// a script runs in cmd.exe, which ends an argument at its first line break, so
// that an agent would get the first line of its prompt.

var shimLine = regexp.MustCompile(`"%(?:~dp0|dp0%)\\?([^"%]+)"\s+%\*`)

// shimTarget returns the program an npm .cmd script in dir starts, or "" when
// the script is something else.
func shimTarget(script, dir string) string {
	m := shimLine.FindStringSubmatch(script)
	if m == nil {
		return ""
	}
	return filepath.Join(append([]string{dir}, strings.Split(m[1], `\`)...)...)
}

// unwrapShim replaces a .cmd or .bat script with the program it starts. Other
// commands are returned as they are.
func unwrapShim(command string, args []string) (path string, newArgs []string, err error) {
	switch strings.ToLower(filepath.Ext(command)) {
	case ".cmd", ".bat":
	default:
		return command, args, nil
	}
	script, err := os.ReadFile(command)
	if err != nil {
		return "", nil, err
	}
	dir := filepath.Dir(command)
	target := shimTarget(string(script), dir)
	switch strings.ToLower(filepath.Ext(target)) {
	case ".exe":
		return target, args, nil
	case "":
		if target == "" {
			break
		}
		fallthrough // a script without an extension, run by node
	case ".js", ".cjs", ".mjs":
		node := filepath.Join(dir, "node.exe")
		if _, statErr := os.Stat(node); statErr != nil {
			if node, err = exec.LookPath("node"); err != nil {
				return "", nil, fmt.Errorf("%s needs Node.js: %w", command, err)
			}
		}
		return node, append([]string{target}, args...), nil
	}
	return "", nil, fmt.Errorf("%s is a script Watchfire cannot pass a prompt to; set the agent's path to its .exe file in Settings", command)
}
