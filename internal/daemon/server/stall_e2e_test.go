//go:build !windows

package server

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/agent"
)

// An agent that ends its turn before the task is done is told to go on; one
// that does not is given up, and the run goes on without that task.
func TestE2EStoppedAgentIsRemindedThenGivenUp(t *testing.T) {
	t.Cleanup(agent.SetStallTimings(100*time.Millisecond, 600*time.Millisecond))
	e := newE2E(t)
	id, dir := e.project("stall", nil, false)
	one := int(e.readyTask(id, "takes the hint"))
	two := int(e.readyTask(id, "does not"))
	three := int(e.readyTask(id, "is fine"))
	hook := `
report() { echo "{\"hook_event_name\":\"$1\"}" >> "$WATCHFIRE_AGENT_EVENTS"; }
report UserPromptSubmit
if [ "$n" = 0001 ]; then
  report Stop
  IFS= read -r line; echo "told $n $line" >> "$log"
  report UserPromptSubmit
elif [ "$n" = 0002 ]; then
  report Stop
  while IFS= read -r line; do echo "told $n" >> "$log"; done
fi
`
	if err := os.WriteFile(e.agentLog+".hook", []byte(hook), 0o644); err != nil {
		t.Fatal(err)
	}
	e.startMode(id, "start-all", 0)
	e.waitFor("the last task on main", 60*time.Second, func() bool { return onMain(e, dir, "task-0003.txt") })
	e.waitFor("the run to end", 20*time.Second, func() bool { return e.srv.AgentManager().ActiveCount() == 0 })

	for n, want := range map[int]bool{one: true, two: false, three: true} {
		task, err := config.LoadTask(dir, n)
		if err != nil || task == nil || task.Success == nil || *task.Success != want {
			t.Fatalf("task %d: %+v, %v; want success %v", n, task, err, want)
		}
		if !want && !strings.Contains(task.FailureReason, "stopped without finishing") {
			t.Errorf("reason %q", task.FailureReason)
		}
	}
	data, _ := os.ReadFile(e.agentLog)
	if got := strings.Count(string(data), "told 0002"); got != 2 {
		t.Errorf("the second agent was reminded %d times, want 2", got)
	}
	if onMain(e, dir, "task-0002.txt") {
		t.Error("a task that was given up was merged")
	}
}
