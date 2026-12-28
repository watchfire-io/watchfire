package mcpserver

import (
	"context"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/watchfire-io/watchfire/proto"
)

func TestSettledWaitsForChecks(t *testing.T) {
	s := &server{projects: &fakeProjectClient{projects: []*pb.Project{
		{ProjectId: "plain"},
		{ProjectId: "checked", Checks: &pb.ProjectChecks{Checks: []*pb.Check{{Name: "test", Command: "make test"}}}},
	}}}
	now, old := timestamppb.Now(), timestamppb.New(time.Now().Add(-time.Hour))
	for name, c := range map[string]struct {
		project string
		task    *pb.Task
		want    bool
	}{
		"no checks, done":            {"plain", &pb.Task{Status: "done"}, true},
		"still ready":                {"checked", &pb.Task{Status: "ready", VerifyState: "fixing"}, false},
		"done, checks about to run":  {"checked", &pb.Task{Status: "done", CompletedAt: now, UpdatedAt: now}, false},
		"done, not noticed yet":      {"checked", &pb.Task{Status: "done", UpdatedAt: old}, false},
		"done again after a fix":     {"checked", &pb.Task{Status: "done", VerifyState: "fixing", CompletedAt: now, UpdatedAt: now}, false},
		"checking":                   {"checked", &pb.Task{Status: "done", VerifyState: "checking"}, false},
		"passed":                     {"checked", &pb.Task{Status: "done", VerifyState: "passed"}, true},
		"parked":                     {"checked", &pb.Task{Status: "done", VerifyState: "failed"}, true},
		"checks do not apply to it":  {"checked", &pb.Task{Status: "done", CompletedAt: old, UpdatedAt: old}, true},
		"stopped, waits for a human": {"checked", &pb.Task{Status: "done", FinishState: "pending"}, true},
	} {
		if got := s.settledWhen(context.Background(), c.project)(c.task); got != c.want {
			t.Errorf("%s: settled = %v, want %v", name, got, c.want)
		}
	}
}
