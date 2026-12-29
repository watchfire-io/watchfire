//go:build !windows

package server

import (
	"context"
	"slices"
	"testing"
	"time"

	pb "github.com/watchfire-io/watchfire/proto"
)

func TestE2EChangesAreReported(t *testing.T) {
	e := newE2E(t)
	id, _ := e.project("live", nil, false)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	stream, err := e.daemon.SubscribeChanges(ctx, &pb.SubscribeChangesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if hello, recvErr := stream.Recv(); recvErr != nil || len(hello.Topics) != 0 {
		t.Fatalf("first message %v, %v", hello, recvErr)
	}
	expect := func(what, project, topic string) {
		t.Helper()
		for {
			c, err := stream.Recv()
			if err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			if (c.ProjectId == project || c.ProjectId == "") && slices.Contains(c.Topics, topic) {
				return
			}
		}
	}
	e.readyTask(id, "one")
	expect("a new task", id, topicTasks)
	e.startMode(id, "chat", 0)
	expect("an agent starting", id, topicSessions)
	if _, err := e.agents.StopAgent(e.ctx(), &pb.ProjectId{ProjectId: id}); err != nil {
		t.Fatal(err)
	}
	expect("an agent ending", id, topicSessions)
	if _, err := e.projects.UnregisterProject(e.ctx(), &pb.ProjectId{ProjectId: id}); err != nil {
		t.Fatal(err)
	}
	expect("a project going away", id, topicProject)
}
