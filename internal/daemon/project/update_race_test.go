package project

import (
	"sync"
	"testing"
)

// The app may send two settings at the same moment; neither may be lost.
func TestConcurrentUpdatesKeepBothChanges(t *testing.T) {
	m := NewManager()
	created, err := m.CreateProject(CreateOptions{Path: newGitDir(t), Name: "race"})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Project.ProjectID
	for i := 0; i < 50; i++ {
		merge, action := i%2 == 0, []string{"keep_branch", "pr"}[i%2]
		var wg sync.WaitGroup
		for _, o := range []UpdateOptions{
			{ProjectID: id, AutoMerge: &merge},
			{ProjectID: id, Workflow: &Workflow{FinishAction: action}},
		} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := m.UpdateProject(o); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		p, err := m.GetProject(id)
		if err != nil {
			t.Fatal(err)
		}
		if p.Project.AutoMerge != merge || p.Project.FinishAction != action {
			t.Fatalf("round %d: auto_merge %v, finish_action %q", i, p.Project.AutoMerge, p.Project.FinishAction)
		}
	}
}
