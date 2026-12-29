package agent

import (
	"errors"
	"testing"

	"github.com/watchfire-io/watchfire/internal/models"
)

// A run whose slot the user took meanwhile is dropped, and frees the slot.
func TestResumeRunGivesWayToTheUser(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := NewManager()
	info := models.RunningAgentInfo{ProjectID: "p", Mode: string(ModeStartAll)}
	m.BeginRecovery([]models.RunningAgentInfo{info})
	m.UpdateRecovery(info)
	m.mu.Lock()
	m.agents["p"] = &RunningAgent{ProjectID: "p"}
	m.mu.Unlock()
	if err := m.ResumeRun(info, nil); !errors.Is(err, ErrSlotTaken) {
		t.Fatalf("ResumeRun = %v", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.inTransit) != 0 || m.chaining["p"] || len(m.chainProject) != 0 {
		t.Fatal("the slot is still held by the dropped run")
	}
}
