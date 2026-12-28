//go:build !windows

package agent

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// processStart returns when a process started, as `ps` prints it, or "" if
// there is no such process. The time zone is fixed so that the value stays
// comparable when the machine's changes.
func processStart(pid int) string {
	cmd := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
	cmd.Env = append(os.Environ(), "TZ=UTC", "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// stopOrphanGroup ends an agent and its children: each agent is started as
// the leader of its own process group.
func stopOrphanGroup(pid int, gone func() bool) {
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	for i := 0; i < 25; i++ {
		if gone() {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}
