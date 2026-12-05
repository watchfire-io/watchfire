package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"

	pb "github.com/watchfire-io/watchfire/proto"
)

// fakeSessionClient serves the three SessionService methods the session
// tools use; every other method panics via the embedded nil interface.
type fakeSessionClient struct {
	pb.SessionServiceClient
	sessions []*pb.Session
	started  []*pb.StartSessionRequest
	stopped  []string
}

func (f *fakeSessionClient) ListSessions(_ context.Context, _ *pb.ListSessionsRequest, _ ...grpc.CallOption) (*pb.SessionList, error) {
	return &pb.SessionList{Sessions: f.sessions}, nil
}

func (f *fakeSessionClient) StartSession(_ context.Context, req *pb.StartSessionRequest, _ ...grpc.CallOption) (*pb.Session, error) {
	f.started = append(f.started, req)
	ws := req.Workspace
	sess := &pb.Session{SessionId: "abc12345", ProjectId: req.ProjectId, Title: "Tidy the readme", Mode: "session", State: "running", Slot: 2, IsRunning: true, Interactive: true, Workspace: ws}
	if ws == "worktree" {
		sess.TaskNumber, sess.Branch = 7, "watchfire/7-tidy-the-readme"
	}
	return sess, nil
}

func (f *fakeSessionClient) StopSession(_ context.Context, req *pb.SessionRef, _ ...grpc.CallOption) (*emptypb.Empty, error) {
	f.stopped = append(f.stopped, req.SessionId)
	return &emptypb.Empty{}, nil
}

func sessionTestServer(sessions *fakeSessionClient) *server {
	s := testServer(&fakeTaskClient{})
	s.sessions = sessions
	return s
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// list_sessions reports each session's type and workspace, and marks the
// project's main agent.
func TestListSessions(t *testing.T) {
	s := sessionTestServer(&fakeSessionClient{sessions: []*pb.Session{
		{Title: "Chat", Mode: "chat", State: "running", Slot: 1, IsRunning: true, Interactive: true, Workspace: "main"},
		{SessionId: "s1", Title: "Explore", Mode: "session", TaskNumber: 9, State: "running", Slot: 2, IsRunning: true, Interactive: true, Workspace: "worktree", Branch: "watchfire/9-explore"},
		{SessionId: "s2", Title: "Lane", Mode: "start-all", TaskNumber: 4, State: "running", Slot: 3, IsRunning: true, Workspace: "worktree"},
		{Title: "Done work", TaskNumber: 5, State: "ready_to_finish", Workspace: "worktree", FinishAction: "ask"},
	}})
	out, err := handleListSessions(context.Background(), s, agentProjectArgs{})
	if err != nil {
		t.Fatal(err)
	}
	got := asJSON(t, out)
	for _, want := range []string{
		`"session_id":"","type":"interactive","workspace":"main","state":"running","running":true,"main_agent":true`,
		`"session_id":"s1","type":"interactive","workspace":"worktree"`,
		`"branch":"watchfire/9-explore"`,
		`"session_id":"s2","type":"automated","workspace":"worktree"`,
		`"session_id":"","type":"automated","workspace":"worktree","state":"ready_to_finish","running":false,"title":"Done work"`,
		`"finish_action":"ask"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("list_sessions missing %s in\n%s", want, got)
		}
	}
}

func TestListSessionsEmptyIsAnArray(t *testing.T) {
	out, err := handleListSessions(context.Background(), sessionTestServer(&fakeSessionClient{}), agentProjectArgs{})
	if err != nil {
		t.Fatal(err)
	}
	if got := asJSON(t, out); !strings.Contains(got, `"sessions":[]`) {
		t.Errorf("want an empty array, got %s", got)
	}
}

func TestStartSessionDefaultsToWorktree(t *testing.T) {
	fake := &fakeSessionClient{}
	out, err := handleStartSession(context.Background(), sessionTestServer(fake), startSessionArgs{Prompt: "  Tidy the readme  "})
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.started) != 1 {
		t.Fatalf("StartSession calls = %d", len(fake.started))
	}
	req := fake.started[0]
	if req.Workspace != "worktree" || req.Prompt != "Tidy the readme" || req.GetMeta().GetOrigin() != "mcp" {
		t.Errorf("request = %+v", req)
	}
	got := asJSON(t, out)
	if !strings.Contains(got, `"started":true`) || !strings.Contains(got, "does not merge by itself") {
		t.Errorf("result = %s", got)
	}
}

func TestStartSessionInMainCheckout(t *testing.T) {
	fake := &fakeSessionClient{}
	out, err := handleStartSession(context.Background(), sessionTestServer(fake), startSessionArgs{Prompt: "Tidy the readme", Workspace: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if fake.started[0].Workspace != "main" {
		t.Errorf("workspace = %q", fake.started[0].Workspace)
	}
	got := asJSON(t, out)
	if !strings.Contains(got, `"workspace":"main"`) || !strings.Contains(got, "main checkout") {
		t.Errorf("result = %s", got)
	}
}

func TestStartSessionValidates(t *testing.T) {
	fake := &fakeSessionClient{}
	s := sessionTestServer(fake)
	if _, err := handleStartSession(context.Background(), s, startSessionArgs{}); err == nil || !strings.Contains(err.Error(), `"prompt" is required`) {
		t.Errorf("want prompt-required error, got %v", err)
	}
	if _, err := handleStartSession(context.Background(), s, startSessionArgs{Prompt: "x", Workspace: "elsewhere"}); err == nil || !strings.Contains(err.Error(), "valid values: worktree, main") {
		t.Errorf("want unknown-workspace error, got %v", err)
	}
	if len(fake.started) != 0 {
		t.Errorf("an invalid request reached the daemon")
	}
}

func TestStopSession(t *testing.T) {
	fake := &fakeSessionClient{sessions: []*pb.Session{
		{Title: "Chat", Mode: "chat", State: "running", IsRunning: true, Interactive: true, Workspace: "main"},
		{SessionId: "s1", Title: "Explore", Mode: "session", State: "running", IsRunning: true, Interactive: true, Workspace: "worktree"},
	}}
	s := sessionTestServer(fake)

	out, err := handleStopSession(context.Background(), s, stopSessionArgs{SessionID: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.stopped) != 1 || fake.stopped[0] != "s1" {
		t.Fatalf("stopped = %v", fake.stopped)
	}
	if got := asJSON(t, out); !strings.Contains(got, `"stopped":true`) || !strings.Contains(got, `"title":"Explore"`) {
		t.Errorf("result = %s", got)
	}

	// Already gone: a no-op, not an error.
	out, err = handleStopSession(context.Background(), s, stopSessionArgs{SessionID: "gone"})
	if err != nil {
		t.Fatal(err)
	}
	if got := asJSON(t, out); !strings.Contains(got, `"stopped":false`) {
		t.Errorf("result = %s", got)
	}

	// The main agent is not a session to stop here.
	if _, err := handleStopSession(context.Background(), s, stopSessionArgs{}); err == nil || !strings.Contains(err.Error(), "stop_agent") {
		t.Errorf("want a pointer to stop_agent, got %v", err)
	}
	if len(fake.stopped) != 1 {
		t.Errorf("stopped = %v, want only s1", fake.stopped)
	}
}
