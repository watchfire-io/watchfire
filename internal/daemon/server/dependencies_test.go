package server

import (
	"testing"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/task"
	"github.com/watchfire-io/watchfire/internal/models"
)

func TestNextReadyTaskWaitsForDependencies(t *testing.T) {
	dir := t.TempDir()
	yes, no := true, false
	save := func(change func(*models.Task)) {
		t.Helper()
		first := &models.Task{Version: 1, TaskNumber: 1, Title: "one", Status: models.TaskStatusDone, Success: &yes}
		change(first)
		second := &models.Task{Version: 1, TaskNumber: 2, Title: "two", Status: models.TaskStatusReady, DependsOn: []int{1}}
		for _, x := range []*models.Task{first, second} {
			if err := config.SaveTask(dir, x); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, c := range map[string]struct {
		first  func(*models.Task)
		busy   map[int]bool
		starts bool
	}{
		"landed":                    {func(*models.Task) {}, nil, true},
		"passed":                    {func(x *models.Task) { x.VerifyState = models.VerifyPassed }, nil, true},
		"accepted by the user":      {func(x *models.Task) { x.VerifyState = models.VerifyOverridden }, nil, true},
		"done, agent still there":   {func(*models.Task) {}, map[int]bool{1: true}, false},
		"being checked":             {func(x *models.Task) { x.VerifyState = models.VerifyChecking }, nil, false},
		"done again after a repair": {func(x *models.Task) { x.VerifyState = models.VerifyFixing }, nil, false},
		"waits for the user":        {func(x *models.Task) { x.FinishState = models.FinishStatePending }, nil, false},
		"failed":                    {func(x *models.Task) { x.Success = &no }, nil, false},
		"deleted":                   {func(x *models.Task) { x.Success = &no; x.Delete() }, nil, true},
	} {
		save(c.first)
		got := nextReadyTask(task.NewManager(), dir, c.busy)
		if (got != nil) != c.starts {
			t.Errorf("%s: started = %v, want %v", name, got != nil, c.starts)
		}
	}
}
