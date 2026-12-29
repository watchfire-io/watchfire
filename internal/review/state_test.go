package review

import (
	"testing"

	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/watchfire-io/watchfire/proto"
)

func TestStateOf(t *testing.T) {
	no := false
	str := func(s string) *string { return &s }
	done := func(edit func(*pb.Task)) *pb.Review {
		task := &pb.Task{TaskNumber: 1, Status: "done"}
		edit(task)
		return &pb.Review{Task: task, TargetBranch: "main"}
	}
	merged := done(func(*pb.Task) {})
	merged.MergeCommit = "abc"
	seen := done(func(x *pb.Task) { x.ReviewedAt = timestamppb.Now() })
	seen.MergeCommit = "abc"
	busy := done(func(x *pb.Task) { x.VerifyState = "failed" })
	busy.Active = true
	for _, c := range []struct {
		r        *pb.Review
		headline string
		first    Action
		has      Action
	}{
		{merged, "Merged into main", Reviewed, Undo},
		{seen, "Merged into main", Unreview, Undo},
		{busy, "Still being worked on", "", ""},
		{done(func(x *pb.Task) {
			x.VerifyState, x.FinishError, x.FailureReason, x.Success = "failed", "checks failed: test", str("checks failed: test"), &no
		}), "Did not pass its checks", Retry, MergeAnyway},
		{done(func(x *pb.Task) {
			x.VerifyState, x.FinishError, x.FailureReason, x.Success = "failed", "the agent reported failure: no key", str("no key"), &no
		}), "The agent reported a failure", Retry, Discard},
		{done(func(x *pb.Task) { x.Success, x.FailureReason = &no, str("no key") }), "The agent reported a failure", Retry, Dismiss},
		{done(func(x *pb.Task) { x.MergeFailureReason = str("conflict") }), "Could not be merged", Merge, Discard},
		{done(func(x *pb.Task) { x.FinishState = "pending" }), "Finished; choose what happens to it", Merge, Finish},
		{done(func(x *pb.Task) { x.UndoneCommit = "abc" }), "Merge undone on main", Changes, Retry},
		{done(func(x *pb.Task) { x.PrUrl, x.PrState = "https://x/1", "merged" }), "Pull request merged", Reviewed, ""},
		{done(func(x *pb.Task) { x.FinishedWith = "push" }), "Pushed", Reviewed, Changes},
	} {
		s := StateOf(c.r)
		var first Action
		if len(s.Actions) > 0 {
			first = s.Actions[0]
		}
		if s.Headline != c.headline || first != c.first || (c.has != "" && !s.Has(c.has)) {
			t.Errorf("got %+v, want %q starting with %q and offering %q", s, c.headline, c.first, c.has)
		}
	}
	if got := Sentence("élan vital"); got != "Élan vital" {
		t.Errorf("Sentence = %q", got)
	}
}

func TestProjectLine(t *testing.T) {
	for want, p := range map[string]*pb.InboxProject{
		"no tasks yet":   {},
		"all tasks done": {Tasks: 3},
		"1 at work, 1 being checked, 2 ready to run, 1 waiting for another task, 1 draft": {
			Tasks: 9, Ready: 3, Blocked: 1, Drafts: 1, Running: []*pb.InboxRun{{}, {Checking: true}},
		},
	} {
		if got := ProjectLine(p); got != want {
			t.Errorf("ProjectLine = %q, want %q", got, want)
		}
	}
}
