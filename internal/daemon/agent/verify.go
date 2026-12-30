package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/metrics"
	"github.com/watchfire-io/watchfire/internal/daemon/notify"
	"github.com/watchfire-io/watchfire/internal/models"
)

// Verified merge (v12). For a project with checks or a reviewer, finished
// work is not merged because its agent says so: the daemon brings the task's
// branch up to date with the branch it lands on, runs the project's checks on
// exactly that tree, and only then moves the target branch. Failures go back
// to an agent, up to maxFixAttempts times; after that the task is parked for
// the user and the run goes on.

const (
	maxFixAttempts = 3
	// maxBaseMoves bounds how often verification starts over because the
	// target branch moved while the checks ran.
	maxBaseMoves = 5
)

// Reasons a verification is canceled.
var (
	errVerifyStopped  = errors.New("stopped by the user")
	errVerifyShutdown = errors.New("the daemon is shutting down")
)

// How verified work leaves the worktree.
const (
	gateNone    = ""
	gateMerge   = "merge"   // into the branch checked out in the project
	gatePublish = "publish" // pushed, or proposed as a pull request
)

// gateFor says which verification a task's work needs before its finish step.
// "Ask" and the keep actions have none: the user decides about that work.
func gateFor(proj *models.Project, t *models.Task, ic *models.IntegrationsConfig) string {
	if proj == nil || !proj.Required() {
		return gateNone
	}
	action := models.ResolveFinishAction(proj, t)
	if action == models.FinishAsk && t.IsSession() && t.Finish == "" && proj.FinishAction == "" {
		action = "" // nobody asked for "ask": with checks, a session ends like a task
	}
	switch action {
	case models.FinishMerge:
		return gateMerge
	case models.FinishPR, models.FinishPush:
		return gatePublish
	case "":
		if !proj.AutoMerge {
			return gateNone
		}
		if ic != nil && ic.GitHub.AutoPRApplies(proj.ProjectID) {
			return gatePublish
		}
		return gateMerge
	}
	return gateNone
}

// NeedsVerification reports whether finishing the task with action runs the
// project's checks first. Work that was already parked does not: finishing it
// is the user's decision to go ahead anyway.
func NeedsVerification(projectPath string, taskNumber int, action string) bool {
	proj, err := config.LoadProject(projectPath)
	if err != nil || proj == nil || !proj.Required() {
		return false
	}
	t, err := config.LoadTask(projectPath, taskNumber)
	if err != nil || t == nil || t.VerifyState == models.VerifyFailed || t.FinishState == models.FinishStateFinished {
		return false
	}
	return action == models.FinishMerge || action == models.FinishPR || action == models.FinishPush
}

// ---- running verifications ----

type verification struct {
	cancel context.CancelCauseFunc
	done   chan struct{}
}

var (
	verifyMu     sync.Mutex
	verifying    = map[string]*verification{}
	verifyQueues sync.Map // projectPath → chan struct{} of size 1: one verification at a time per project
)

func verifyKey(projectPath string, taskNumber int) string {
	return fmt.Sprintf("%s|%d", projectPath, taskNumber)
}

func beginVerification(projectPath string, taskNumber int) (ctx context.Context, end func(), ok bool) {
	key := verifyKey(projectPath, taskNumber)
	verifyMu.Lock()
	defer verifyMu.Unlock()
	if _, busy := verifying[key]; busy {
		return nil, nil, false
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	v := &verification{cancel: cancel, done: make(chan struct{})}
	verifying[key] = v
	return ctx, func() {
		verifyMu.Lock()
		delete(verifying, key)
		verifyMu.Unlock()
		cancel(nil)
		close(v.done)
	}, true
}

// IsVerifying reports whether a task's work is being checked right now.
func IsVerifying(projectPath string, taskNumber int) bool {
	verifyMu.Lock()
	defer verifyMu.Unlock()
	_, ok := verifying[verifyKey(projectPath, taskNumber)]
	return ok
}

// StopVerification ends a task's running checks and waits for them to wind
// down. The work is kept and waits for the user. It is a no-op when nothing
// is being checked.
func StopVerification(projectPath string, taskNumber int) {
	verifyMu.Lock()
	v := verifying[verifyKey(projectPath, taskNumber)]
	verifyMu.Unlock()
	if v == nil {
		return
	}
	v.cancel(errVerifyStopped)
	select {
	case <-v.done:
	case <-time.After(20 * time.Second):
	}
}

func cancelVerifications(cause error) {
	verifyMu.Lock()
	defer verifyMu.Unlock()
	for _, v := range verifying {
		v.cancel(cause)
	}
}

// ---- verification ----

// verifyOutcome is what one verification found.
type verifyOutcome struct {
	result  *models.VerifyResult // passed or failed; nil when nothing was verified
	blocked string               // why the work could not be verified at all
	empty   bool                 // the branch adds nothing to its target
	base    string
	tip     string
}

// verifyWork checks a task's work: on top of the current target branch when
// it will be merged, as it is when it will be published.
func verifyWork(ctx context.Context, projectPath string, proj *models.Project, t *models.Task, kind string) verifyOutcome {
	// Without it every check would fail, and an agent would be sent to fix that.
	if err := checkSandbox(projectSandbox(proj)); err != nil {
		return verifyOutcome{blocked: "the checks could not run: " + err.Error()}
	}
	ws := config.WorkspaceOf(projectPath, t)
	if err := ensureCheckout(projectPath, ws); err != nil {
		return verifyOutcome{blocked: err.Error()}
	}
	// Committing in the middle of a merge would conclude it, markers and all.
	open := unmergedFiles(ws.Path)
	if len(open) > 0 {
		_ = gitRun(ws.Path, "merge", "--abort")
	} else {
		autoCommitUncommittedChanges(ws.Path, ws.Branch)
		if dirty := trackedChanges(ws.Path); dirty != "" {
			return verifyOutcome{blocked: "the work could not be committed:\n" + dirty}
		}
		// The checks would not see these files, and cleaning up deletes them.
		if left, _ := gitOutputErr(ws.Path, "ls-files", "--others", "--exclude-standard", "--directory"); left != "" {
			return verifyOutcome{blocked: "some files could not be committed:\n" + left}
		}
	}
	previous, _ := config.LoadVerifyResult(projectPath, t.TaskNumber)

	result := &models.VerifyResult{
		Version: 1, TaskNumber: t.TaskNumber, Status: models.CheckRunning,
		Attempt: t.VerifyAttempts + 1, StartedAt: time.Now().UTC(),
	}
	save := func() {
		if err := config.SaveVerifyResult(projectPath, result); err != nil {
			config.ProjectLogf(proj.ProjectID, "[verify] Task #%04d: could not save the result: %v", t.TaskNumber, err)
		}
	}
	finish := func(status string) {
		now := time.Now().UTC()
		result.Status, result.FinishedAt = status, &now
		save()
	}

	nothingToLand := func(base string) verifyOutcome {
		// Do not leave an earlier failure behind as the last word.
		if t.VerifyAttempts > 0 {
			result.BaseCommit = base
			finish(models.CheckPassed)
		}
		return verifyOutcome{empty: true, base: base}
	}

	var base string
	var err error
	if kind == gateMerge {
		if base, err = gitOutputErr(projectPath, "rev-parse", "HEAD"); err != nil {
			return verifyOutcome{blocked: "could not read the target branch: " + err.Error()}
		}
		if gitRun(projectPath, "diff", "--quiet", base+"..."+ws.Branch) == nil {
			return nothingToLand(base)
		}
		result.BaseCommit = base
		if len(open) > 0 {
			result.Conflicts = open
			finish(models.CheckFailed)
			return verifyOutcome{result: result, base: base}
		}
		if out, mergeErr := gitCombined(ws.Path, "merge", "--ff", "--no-edit", "--no-verify",
			"-m", "Merge the latest target branch into "+ws.Branch, base); mergeErr != nil {
			conflicts := unmergedFiles(ws.Path)
			_ = gitRun(ws.Path, "merge", "--abort")
			if len(conflicts) == 0 {
				return verifyOutcome{blocked: "could not bring the branch up to date: " + out}
			}
			result.Conflicts = conflicts
			finish(models.CheckFailed)
			return verifyOutcome{result: result, base: base}
		}
		if previous != nil && len(previous.Conflicts) > 0 {
			if left := withConflictMarkers(ws.Path, previous.Conflicts); len(left) > 0 {
				result.Conflicts = left
				finish(models.CheckFailed)
				return verifyOutcome{result: result, base: base}
			}
		}
		if gitRun(ws.Path, "diff", "--quiet", base, "HEAD") == nil {
			return nothingToLand(base) // the target has these changes already
		}
	} else {
		target := taskBaseRef(proj, t)
		if target == "" {
			target = "HEAD"
		}
		if base, err = gitOutputErr(projectPath, "merge-base", target, ws.Branch); err != nil {
			return verifyOutcome{blocked: "could not compare the branch with " + target}
		}
		if gitRun(projectPath, "diff", "--quiet", base, ws.Branch) == nil {
			return nothingToLand(base)
		}
		result.BaseCommit = base
	}
	tip, err := gitOutputErr(ws.Path, "rev-parse", "HEAD")
	if err != nil {
		return verifyOutcome{blocked: "could not read the branch: " + err.Error()}
	}
	result.Commit = tip
	out := verifyOutcome{result: result, base: base, tip: tip}
	// Whatever a check or the reviewer changed or left behind is not part of
	// the work: that was all committed above. Ignored files (dependencies,
	// caches) stay.
	restore := func() {
		_ = gitRun(ws.Path, "reset", "--hard", tip)
		_ = gitRun(ws.Path, "clean", "-fd")
	}
	// Recovery cleans up after a result that still says "running", so it has
	// to say that for as long as there may be something to clean up, and no
	// longer: see cleanInterruptedChecks.
	stopped := func() verifyOutcome {
		restore()
		_ = config.RemoveVerifyResult(projectPath, t.TaskNumber)
		return out
	}
	started := func(pid int) {
		result.PID, result.ProcessStart = pid, processStart(pid)
		save()
	}

	failed := false
	for _, c := range proj.Checks {
		result.Checks = append(result.Checks, models.CheckResult{Name: c.Name, Command: c.Command, Status: models.CheckRunning})
		save()
		r := runCheck(ctx, projectPath, proj, ws, t.TaskNumber, c, started)
		if ctx.Err() != nil {
			return stopped()
		}
		result.PID, result.ProcessStart = 0, ""
		result.Checks[len(result.Checks)-1] = r
		config.ProjectLogf(proj.ProjectID, "[verify] Task #%04d: %s %s in %s", t.TaskNumber, r.Name, r.Status, time.Duration(r.DurationMs)*time.Millisecond)
		failed = failed || r.Status != models.CheckPassed
	}
	if !failed && proj.Reviewer != "" {
		result.Review = &models.ReviewResult{Agent: proj.Reviewer, Status: models.CheckRunning}
		save()
		result.Review = runReview(ctx, projectPath, proj, t, ws, base, tip, started)
		if ctx.Err() != nil {
			return stopped()
		}
		result.PID, result.ProcessStart = 0, ""
		config.ProjectLogf(proj.ProjectID, "[verify] Task #%04d: review by %s: %s%s", t.TaskNumber, proj.Reviewer, result.Review.Status, result.Review.Error)
		failed = result.Review.Status == models.CheckFailed
	}
	restore()
	if failed {
		finish(models.CheckFailed)
	} else {
		finish(models.CheckPassed)
	}
	return out
}

// unmergedFiles lists the files a merge in progress has left in conflict.
func unmergedFiles(dir string) []string {
	out, _ := gitOutputErr(dir, "-c", "core.quotepath=off", "diff", "--name-only", "--diff-filter=U")
	return nonEmptyLines(out)
}

// withConflictMarkers returns those of the files whose committed version
// still has conflict markers in it.
func withConflictMarkers(dir string, files []string) []string {
	args := append([]string{"-c", "core.quotepath=off", "grep", "-l", "-E", "^(<<<<<<<|>>>>>>>) ", "HEAD", "--"}, files...)
	out, _ := gitOutputErr(dir, args...)
	lines := nonEmptyLines(out)
	for i := range lines {
		lines[i] = strings.TrimPrefix(lines[i], "HEAD:")
	}
	return lines
}

func nonEmptyLines(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == '\n' })
}

// ensureCheckout makes sure the task's worktree is there, on its branch.
func ensureCheckout(projectPath string, ws config.Workspace) error {
	if _, err := os.Stat(ws.Path); err != nil {
		if !branchExists(projectPath, ws.Branch) {
			return fmt.Errorf("branch %s no longer exists", ws.Branch)
		}
		_ = gitRun(projectPath, "worktree", "prune")
		if out, err := gitCombined(projectPath, "worktree", "add", ws.Path, ws.Branch); err != nil {
			return fmt.Errorf("could not check out %s: %s", ws.Branch, out)
		}
	}
	if on, err := gitOutputErr(ws.Path, "rev-parse", "--abbrev-ref", "HEAD"); err != nil || on != ws.Branch {
		return fmt.Errorf("the worktree is on %q instead of %s", on, ws.Branch)
	}
	return nil
}

// verifyAndFinish verifies a done task and carries out its finish step.
func verifyAndFinish(fns taskDoneFns, projectPath string, taskNumber int, bus *notify.Bus) TaskDoneResult {
	ctx, end, ok := beginVerification(projectPath, taskNumber)
	if !ok {
		return TaskDoneResult{Outcome: TaskDoneOK} // somebody else is on it
	}
	defer end()

	f := &verifiedFinish{fns: fns, projectPath: projectPath, taskNumber: taskNumber, bus: bus}
	if !f.update(func(t *models.Task) {
		t.VerifyState, t.FinishState, t.FinishError = models.VerifyChecking, "", ""
	}) {
		return TaskDoneResult{Outcome: TaskDoneOK}
	}
	if f.task.Success != nil && !*f.task.Success {
		// The agent gave up. It has been reported; there is nothing to check.
		reason := "the agent reported failure"
		if f.task.FailureReason != "" {
			reason += ": " + f.task.FailureReason
		}
		if ws := config.WorkspaceOf(projectPath, f.task); len(unmergedFiles(ws.Path)) > 0 {
			_ = gitRun(ws.Path, "merge", "--abort")
		}
		f.park(reason, false)
		return TaskDoneResult{Outcome: TaskDoneOK}
	}

	v, _ := verifyQueues.LoadOrStore(projectPath, make(chan struct{}, 1))
	queue := v.(chan struct{})
	select {
	case queue <- struct{}{}:
		defer func() { <-queue }()
	case <-ctx.Done():
		return f.canceled(ctx)
	}

	if fns.ComputeCodeStats != nil {
		f.stats = fns.ComputeCodeStats(projectPath, f.proj.ProjectID, taskNumber)
	}
	for range maxBaseMoves {
		// The user may have changed the task or the project since the last
		// look, so what has to happen is decided afresh each time.
		if !f.refresh() {
			return TaskDoneResult{Outcome: TaskDoneOK}
		}
		kind := f.gate()
		if kind == gateNone {
			return f.release()
		}
		out := verifyOutcome{}
		if ctx.Err() == nil {
			out = verifyWork(ctx, projectPath, f.proj, f.task, kind)
		}
		switch {
		case ctx.Err() != nil:
			return f.canceled(ctx)
		case out.blocked != "":
			f.pend(out.blocked, true)
			return TaskDoneResult{Outcome: TaskDoneOK}
		case out.result != nil && out.result.Status == models.CheckFailed:
			return f.failed(out.result)
		}
		if kind == gatePublish {
			if res, published := f.publish(); published {
				return res
			}
			continue
		}
		if done := f.merge(out); done {
			return TaskDoneResult{Outcome: TaskDoneOK}
		}
		config.ProjectLogf(f.proj.ProjectID, "[verify] Task #%04d: the target branch or the task changed while the checks ran — checking again", taskNumber)
	}
	f.pend("the target branch kept moving while the checks ran", true)
	return TaskDoneResult{Outcome: TaskDoneOK}
}

// verifiedFinish carries out the end of a verification. Every step reloads
// the task under the project lock: checks take minutes, and the user may have
// changed or deleted the task meanwhile.
type verifiedFinish struct {
	fns         taskDoneFns
	projectPath string
	taskNumber  int
	bus         *notify.Bus
	proj        *models.Project
	task        *models.Task
	stats       metrics.CodeStats
	prFailed    bool // auto-PR could not open one: the work is merged instead
}

// gate is gateFor on the state last loaded.
func (f *verifiedFinish) gate() string {
	ic, _ := f.fns.LoadIntegrations()
	kind := gateFor(f.proj, f.task, ic)
	if kind == gatePublish && f.prFailed && models.ResolveFinishAction(f.proj, f.task) == "" {
		return gateMerge
	}
	return kind
}

// canceled ends a verification that was told to stop.
func (f *verifiedFinish) canceled(ctx context.Context) TaskDoneResult {
	if errors.Is(context.Cause(ctx), errVerifyShutdown) {
		return TaskDoneResult{Outcome: TaskDoneInterrupted}
	}
	f.pend("the checks were stopped", false)
	return TaskDoneResult{Outcome: TaskDoneOK}
}

// release hands work that no longer needs verification to the plain finish
// step.
func (f *verifiedFinish) release() TaskDoneResult {
	f.update(func(t *models.Task) { t.VerifyState, t.VerifyAttempts = "", 0 })
	defer lockProject(f.projectPath)()
	return handleTaskDoneWith(f.fns, f.projectPath, f.taskNumber, config.TaskWorktreePath(f.projectPath, f.taskNumber), f.bus)
}

// load refreshes project and task and reports whether the task is still done
// and unfinished. Must hold the project lock.
func (f *verifiedFinish) load() bool {
	proj, err := f.fns.LoadProject(f.projectPath)
	if err != nil || proj == nil {
		return false
	}
	t, err := f.fns.LoadTask(f.projectPath, f.taskNumber)
	if err != nil || t == nil || t.IsDeleted() || t.Status != models.TaskStatusDone || t.FinishState == models.FinishStateFinished {
		return false
	}
	f.proj, f.task = proj, t
	return true
}

func (f *verifiedFinish) refresh() bool {
	defer lockProject(f.projectPath)()
	return f.load()
}

func (f *verifiedFinish) save() {
	f.task.UpdatedAt = time.Now().UTC()
	if err := f.fns.SaveTask(f.projectPath, f.task); err != nil {
		config.ProjectLogf(f.proj.ProjectID, "[verify] Failed to save task #%04d: %v", f.taskNumber, err)
	}
}

func (f *verifiedFinish) update(change func(*models.Task)) bool {
	defer lockProject(f.projectPath)()
	if !f.load() {
		return false
	}
	change(f.task)
	f.save()
	return true
}

// pend keeps the work for the user without a verdict on it.
func (f *verifiedFinish) pend(reason string, tell bool) {
	if !f.update(func(t *models.Task) {
		t.VerifyState, t.FinishState, t.FinishError = "", models.FinishStatePending, reason
	}) {
		return
	}
	config.ProjectLogf(f.proj.ProjectID, "[verify] Task #%04d waits for you: %s", f.taskNumber, reason)
	if tell {
		emitTaskDoneFailure(f.bus, f.proj.ProjectID, f.projectPath, f.proj.Name, f.taskNumber, reason)
	}
}

// park gives up on a task until the user looks at it.
func (f *verifiedFinish) park(reason string, tell bool) {
	if !f.update(func(t *models.Task) {
		failed := false
		if t.Success == nil || *t.Success {
			t.Success, t.FailureReason = &failed, reason
		}
		t.VerifyState, t.FinishState, t.FinishError = models.VerifyFailed, models.FinishStatePending, reason
	}) {
		return
	}
	config.ProjectLogf(f.proj.ProjectID, "[verify] Task #%04d parked: %s", f.taskNumber, reason)
	if tell {
		emitTaskDoneFailure(f.bus, f.proj.ProjectID, f.projectPath, f.proj.Name, f.taskNumber, reason)
	}
}

// failed sends the work back to an agent, or parks it.
func (f *verifiedFinish) failed(r *models.VerifyResult) TaskDoneResult {
	reason := r.Summary()
	if f.task.VerifyAttempts >= maxFixAttempts {
		f.park(fmt.Sprintf("%s (after %d attempts to fix it)", reason, maxFixAttempts), true)
		return TaskDoneResult{Outcome: TaskDoneOK}
	}
	attempt := f.task.VerifyAttempts + 1
	if !f.update(func(t *models.Task) {
		t.Reopen()
		t.Status, t.VerifyState, t.VerifyAttempts = models.TaskStatusReady, models.VerifyFixing, attempt
	}) {
		return TaskDoneResult{Outcome: TaskDoneOK}
	}
	config.ProjectLogf(f.proj.ProjectID, "[verify] Task #%04d: %s — back to the agent (attempt %d of %d)", f.taskNumber, reason, attempt, maxFixAttempts)
	return TaskDoneResult{Outcome: TaskDoneFix, Reason: reason}
}

// publish hands verified work to the PR or push step. It returns false when
// the work needs another look: the finish action was changed, or auto-PR (the
// v7 setting) could not open one, which falls back to a merge.
func (f *verifiedFinish) publish() (TaskDoneResult, bool) {
	defer lockProject(f.projectPath)()
	if !f.load() {
		return TaskDoneResult{Outcome: TaskDoneOK}, true
	}
	if f.gate() != gatePublish {
		return TaskDoneResult{}, false
	}
	if action := models.ResolveFinishAction(f.proj, f.task); action != "" {
		f.task.VerifyState = models.VerifyPassed
		res, _ := runFinishAction(f.fns, f.proj, f.task, f.projectPath, action, f.bus)
		return res, true
	}
	if !tryAutoPR(f.fns, f.proj, f.task, f.projectPath, f.taskNumber, f.bus, f.stats) {
		f.prFailed = true
		return TaskDoneResult{}, false
	}
	f.task.VerifyState = models.VerifyPassed
	f.save()
	return TaskDoneResult{Outcome: TaskDoneOK}, true
}

// merge lands exactly the verified commit. It returns false when the target
// branch has moved since, so that the result would be something untested, or
// when the task is no longer to be merged.
func (f *verifiedFinish) merge(out verifyOutcome) bool {
	unlock := lockProject(f.projectPath)
	if !f.load() {
		unlock()
		return true
	}
	if f.gate() != gateMerge {
		unlock()
		return false
	}
	ws := config.WorkspaceOf(f.projectPath, f.task)
	if !out.empty {
		if head, err := gitOutputErr(f.projectPath, "rev-parse", "HEAD"); err != nil || head != out.base {
			unlock()
			return false
		}
		if err := landCommit(f.projectPath, ws.Branch, out.base, out.tip); err != nil {
			unlock()
			if errors.Is(err, errTargetMoved) {
				return false
			}
			f.pend("the checks passed, but the merge did not: "+err.Error(), true)
			return true
		}
		config.ProjectLogf(f.proj.ProjectID, "[verify] Task #%04d passed and was merged", f.taskNumber)
	}
	defer unlock()
	recordCodeStats(f.fns, f.proj, f.task, f.projectPath, !out.empty, models.MergeKindSilent, f.stats)

	configured := models.ResolveFinishAction(f.proj, f.task) == models.FinishMerge
	if configured || f.proj.AutoDeleteBranch {
		mode := BranchDeleteForce
		if out.empty {
			mode = BranchDeleteSafe
		}
		if err := RemoveWorkspace(f.projectPath, ws.Branch, ws.Path, mode); err != nil {
			config.ProjectLogf(f.proj.ProjectID, "[verify] Failed to remove worktree for task #%04d: %v", f.taskNumber, err)
		}
	}
	f.task.VerifyState = models.VerifyPassed
	f.task.FinishState, f.task.FinishedWith, f.task.FinishError = models.FinishStateFinished, models.FinishMerge, ""
	f.task.MergeFailureReason = ""
	f.save()
	return true
}

// errTargetMoved means that the target branch is no longer at the commit the
// work was tested on.
var errTargetMoved = errors.New("the target branch moved")

// landCommit merges tip, which contains base, into the branch checked out at
// projectPath, provided that branch is still at base. The project lock does
// not cover everybody who commits there (the user, a session in the checkout,
// the commit before an agent starts), so the merge commit is made first, with
// exactly the tested tree, and the branch is only fast-forwarded to it: git
// itself refuses when the branch has moved. Unlike MergeBranch it never resets
// the checkout: git also refuses when the merge would touch a file the user is
// editing, and leaves other edits alone.
func landCommit(projectPath, branch, base, tip string) error {
	if gitRun(projectPath, "rev-parse", "--verify", "--quiet", "MERGE_HEAD") == nil {
		return errors.New("the project checkout has a merge in progress")
	}
	args := []string{"commit-tree", tip + "^{tree}", "-p", base, "-p", tip, "-m", "Merge " + branch}
	if sign, _ := gitOutputErr(projectPath, "config", "--type=bool", "commit.gpgsign"); sign == "true" {
		args = append(args, "-S") // commit-tree does not read the setting
	}
	merge, err := gitOutputErr(projectPath, args...)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return errors.New(strings.TrimSpace(string(exit.Stderr)))
		}
		return err
	}
	for try := 0; ; try++ {
		out, err := gitCombined(projectPath, "merge", "--ff-only", "--no-verify", merge)
		if err == nil {
			return nil
		}
		if head, headErr := gitOutputErr(projectPath, "rev-parse", "HEAD"); headErr == nil && head != base {
			return errTargetMoved
		}
		if try == 10 || !strings.Contains(out, "index.lock") {
			return errors.New(out)
		}
		time.Sleep(200 * time.Millisecond) // somebody is committing right now
	}
}

// fixNote is the part of a task prompt that tells an agent what to repair, or
// "" when the task is not coming back from a failed verification.
func fixNote(projectPath string, t *models.Task) string {
	if t.VerifyState != models.VerifyFixing {
		return ""
	}
	r, err := config.LoadVerifyResult(projectPath, t.TaskNumber)
	if err != nil || r == nil || r.Status != models.CheckFailed {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n### This task was already worked on — repair it\n\n")
	b.WriteString("The work is committed on your branch, but it did not pass Watchfire's verification: " + r.Summary() + ".\n")
	b.WriteString("Do not start over. Look at what is there (`git log`, `git diff " + r.BaseCommit + "`), fix the cause, and check it the same way before you set the task to done again.\n")
	b.WriteString("Never make a check pass by deleting, skipping or weakening tests or the checks themselves. If a failure has nothing to do with this task, fix it when the fix is small and safe; otherwise set success: false and say so in failure_reason.\n")
	if len(r.Conflicts) > 0 {
		fmt.Fprintf(&b, "\n**Merge conflict.** Run `git merge %s` in your worktree, resolve the conflicts so that both sides' intent survives, and commit the merge. If git says there is nothing to merge, the markers are still in the files. Conflicting files:\n", r.BaseCommit)
		for _, f := range r.Conflicts {
			b.WriteString("- " + f + "\n")
		}
	}
	for _, c := range r.Checks {
		if c.Status != models.CheckFailed && c.Status != models.CheckTimedOut {
			continue
		}
		fmt.Fprintf(&b, "\n**%s** (`%s`) %s. End of its output:\n\n````\n%s\n````\n", c.Name, c.Command, strings.ReplaceAll(c.Status, "_", " "), lastBytes(c.Output, 8000))
	}
	if r.Review != nil && r.Review.Status == models.CheckFailed {
		fmt.Fprintf(&b, "\n**Review by %s.** It asked for these changes. Make the ones that are right; where it is mistaken, leave the code as it is and explain why in a commit message.\n\n````\n%s\n````\n", r.Review.Agent, lastBytes(r.Review.Text, 12000))
	}
	return b.String()
}

// changeNote is what the user asked for after looking at an earlier result.
func changeNote(t *models.Task) string {
	return "\n\n### The user asked for changes\n\n" +
		"This task was worked on before, and the user has looked at the result. If your branch already holds commits for it, build on them; do not start over. This is what they want changed:\n\n" +
		lastBytes(t.ChangeRequest, 24000) + "\n"
}

// checksNote tells an agent which checks its work will have to pass.
func checksNote(proj *models.Project) string {
	if proj == nil || len(proj.Checks) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n### Checks\n\nWatchfire runs these commands in your worktree when you are done, on top of the latest target branch, and merges the work only if they pass. Run them yourself before you set the task to done:\n\n")
	for _, c := range proj.Checks {
		b.WriteString("- `" + c.Command + "`\n")
	}
	return b.String()
}

func lastBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[len(s)-n:]
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return "[…]\n" + s
}

// closeEndedSession marks a hand-started session done when its agent has
// ended by itself and the project merges verified work, so that it is checked
// and merged like a task. A session the user stopped, one whose agent
// crashed, and one that changed nothing keep waiting, as in v11.
func closeEndedSession(projectPath string, taskNumber int) {
	defer lockProject(projectPath)()
	proj, err := config.LoadProject(projectPath)
	if err != nil || proj == nil {
		return
	}
	t, err := config.LoadTask(projectPath, taskNumber)
	if err != nil || t == nil || !t.IsSession() || t.Status == models.TaskStatusDone || t.FinishState != "" {
		return
	}
	// A follow-up belongs to its pull request, and a session started from
	// some other branch would bring that branch's commits along.
	if t.FollowUpOf > 0 {
		return
	}
	if base := taskBaseRef(proj, t); base != "" && gitRun(projectPath, "merge-base", "--is-ancestor", base, "HEAD") != nil {
		return
	}
	ic, _ := config.LoadIntegrations()
	if gateFor(proj, t, ic) != gateMerge {
		return
	}
	ws := config.WorkspaceOf(projectPath, t)
	if len(unmergedFiles(ws.Path)) > 0 {
		return
	}
	autoCommitUncommittedChanges(ws.Path, ws.Branch)
	if gitRun(projectPath, "diff", "--quiet", "HEAD..."+ws.Branch) == nil {
		return
	}
	t.MarkDone(true, "")
	if err := config.SaveTask(projectPath, t); err != nil {
		config.ProjectLogf(proj.ProjectID, "[verify] Failed to close session #%04d: %v", taskNumber, err)
	}
}

// RestoreChecks undoes a change an automated agent made to what its own work
// must pass. Changes made through Watchfire during the run are kept.
func RestoreChecks(projectPath string, before models.ProjectChecks) bool {
	// Nearly always nothing changed; do not wait behind a push for that.
	if proj, err := config.LoadProject(projectPath); err != nil || proj == nil || proj.ProjectChecks.Equal(before) {
		return false
	}
	defer lockProject(projectPath)()
	proj, err := config.LoadProject(projectPath)
	if err != nil || proj == nil || proj.ProjectChecks.Equal(before) || config.ChecksApproved(proj.ProjectID, proj.ProjectChecks) {
		return false
	}
	proj.ProjectChecks = before
	if err := config.SaveProject(projectPath, proj); err != nil {
		config.ProjectLogf(proj.ProjectID, "[verify] Could not restore the project's checks: %v", err)
		return false
	}
	return true
}
