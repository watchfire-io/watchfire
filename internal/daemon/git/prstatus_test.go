package git

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestParsePRURL(t *testing.T) {
	ref, ok := ParsePRURL("https://github.com/elastic/kibana/pull/4321")
	if !ok || ref.Repo != "elastic/kibana" || ref.Number != 4321 || ref.hostname() != "" {
		t.Errorf("github.com URL → %+v ok=%v", ref, ok)
	}
	ref, ok = ParsePRURL("https://GHE.example.com/team/app/pull/7/files")
	if !ok || ref.Repo != "team/app" || ref.Number != 7 || ref.hostname() != "ghe.example.com" {
		t.Errorf("enterprise URL → %+v ok=%v", ref, ok)
	}
	for _, bad := range []string{"", "https://github.com/a/b/issues/3", "https://github.com/a/pull/3", "not a url", "https://github.com/a/b/pull/0"} {
		if _, ok := ParsePRURL(bad); ok {
			t.Errorf("%q parsed as a PR URL", bad)
		}
	}
}

func prStatus(t *testing.T, pr, review string) *PRStatus {
	t.Helper()
	withFakeGH(t, "")
	t.Setenv("FAKEGH_PR", pr)
	t.Setenv("FAKEGH_REVIEW", review)
	st, err := GetPRStatus(context.Background(), t.TempDir(), PRRef{Host: "github.com", Repo: "owner/repo", Number: 5})
	if err != nil {
		t.Fatalf("GetPRStatus(%s,%s): %v", pr, review, err)
	}
	return st
}

func TestGetPRStatusScenarios(t *testing.T) {
	st := prStatus(t, "", "")
	if st.State != PRStateOpen || st.Checks != PRChecksPassing || st.Review != PRReviewNone || st.HeadBranch != "fix/9-crash" {
		t.Errorf("open+passing → %+v", st)
	}

	// Check runs AND commit statuses both count: CI systems use either.
	st = prStatus(t, "failing", "changes")
	if st.Checks != PRChecksFailing || len(st.FailedChecks) != 2 {
		t.Fatalf("failing → checks %q, failed %+v", st.Checks, st.FailedChecks)
	}
	if st.FailedChecks[0].Name != "unit tests" || st.FailedChecks[0].Summary != "3 tests failed" || st.FailedChecks[1].Name != "buildkite/ci" {
		t.Errorf("failed checks = %+v", st.FailedChecks)
	}
	// alice asked for changes, then left a comment: her verdict stands, and
	// bob's approval does not outweigh it.
	if st.Review != PRReviewChangesRequested {
		t.Errorf("review = %q, want changes_requested", st.Review)
	}
	found := false
	for _, r := range st.Reviews {
		if r.Author == "alice" && strings.Contains(r.Body, "add a test") {
			found = true
		}
	}
	if !found {
		t.Errorf("alice's review text missing: %+v", st.Reviews)
	}

	if st = prStatus(t, "pending", "approved"); st.Checks != PRChecksPending || st.Review != PRReviewApproved {
		t.Errorf("pending+approved → checks %q review %q (a later approval replaces the same reviewer's request)", st.Checks, st.Review)
	}
	if st = prStatus(t, "nochecks", ""); st.Checks != PRChecksNone {
		t.Errorf("no checks → %q", st.Checks)
	}
	if st = prStatus(t, "draft", ""); st.State != PRStateDraft {
		t.Errorf("draft → %q", st.State)
	}
}

func TestGetPRStatusFinishedPRsSkipCIAndReviews(t *testing.T) {
	withFakeGH(t, "")
	logPath := os.Getenv("FAKEGH_LOG")
	for pr, want := range map[string]string{"merged": PRStateMerged, "closed": PRStateClosed} {
		_ = os.Remove(logPath)
		t.Setenv("FAKEGH_PR", pr)
		st, err := GetPRStatus(context.Background(), t.TempDir(), PRRef{Repo: "owner/repo", Number: 5})
		if err != nil || st.State != want {
			t.Fatalf("%s → %+v, %v", pr, st, err)
		}
		logged, _ := os.ReadFile(logPath) //nolint:gosec // test-controlled
		if strings.Contains(string(logged), "check-runs") || strings.Contains(string(logged), "reviews") {
			t.Errorf("%s PR still queried checks/reviews:\n%s", pr, logged)
		}
	}
}

func TestGetPRStatusErrors(t *testing.T) {
	withFakeGH(t, "")
	t.Setenv("FAKEGH_PR", "missing")
	if _, err := GetPRStatus(context.Background(), t.TempDir(), PRRef{Repo: "owner/repo", Number: 5}); err == nil {
		t.Errorf("missing PR did not error")
	}
	if _, err := GetPRStatus(context.Background(), t.TempDir(), PRRef{}); err == nil {
		t.Errorf("empty ref did not error")
	}
	withFakeGH(t, "unauthenticated")
	if _, err := GetPRStatus(context.Background(), t.TempDir(), PRRef{Repo: "owner/repo", Number: 5}); err == nil {
		t.Errorf("unauthenticated gh did not error")
	}
}

func TestFollowUpPrompt(t *testing.T) {
	withFakeGH(t, "")
	inline, err := GetPRReviewComments(context.Background(), t.TempDir(), PRRef{Repo: "owner/repo", Number: 5})
	if err != nil || len(inline) != 1 {
		t.Fatalf("inline comments = %+v, %v (blank ones must be dropped)", inline, err)
	}
	st := &PRStatus{
		FailedChecks: []FailedCheck{{Name: "unit tests", Summary: "3 tests failed", URL: "https://ci/1"}},
		Reviews:      []ReviewNote{{Author: "alice", State: "changes_requested", Body: "Please add a test."}},
	}
	p := FollowUpPrompt("https://github.com/owner/repo/pull/5", "Keep the public API unchanged.", st, inline)
	for _, want := range []string{
		"Keep the public API unchanged.", "https://github.com/owner/repo/pull/5",
		"unit tests: 3 tests failed (https://ci/1)", "**@alice** (changes requested)", "Please add a test.",
		"`src/a.go:12`", "This can be nil.", "do not push",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt missing %q:\n%s", want, p)
		}
	}
	if !strings.HasPrefix(p, "Keep the public API unchanged.") {
		t.Errorf("the user's instruction must come first")
	}
	// With no instruction and no feedback there is still a usable prompt.
	if p := FollowUpPrompt("https://x/a/b/pull/1", "", &PRStatus{}, nil); !strings.Contains(p, "Address the outstanding feedback") {
		t.Errorf("default prompt = %q", p)
	}
}
