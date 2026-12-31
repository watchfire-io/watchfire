package agent

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/watchfire-io/watchfire/internal/config"
)

// EnsureWorktree creates a git worktree for the given task if it doesn't exist.
// Returns the worktree path.
// Path: <projectPath>/.watchfire/worktrees/<paddedTaskNumber>/
// Branch: watchfire/<paddedTaskNumber>
func EnsureWorktree(projectPath string, taskNumber int) (string, error) {
	padded := fmt.Sprintf("%04d", taskNumber)
	worktreePath := filepath.Join(projectPath, ".watchfire", "worktrees", padded)
	branchName := fmt.Sprintf("watchfire/%s", padded)

	// Reuse existing worktree
	if info, err := os.Stat(worktreePath); err == nil && info.IsDir() {
		return worktreePath, nil
	}

	// Ensure parent directory exists
	if err := os.MkdirAll(filepath.Join(projectPath, ".watchfire", "worktrees"), 0o755); err != nil {
		return "", fmt.Errorf("failed to create worktrees directory: %w", err)
	}

	// Prune stale worktree tracking (best-effort — handles manually deleted directories)
	pruneCmd := exec.Command("git", "worktree", "prune")
	pruneCmd.Dir = projectPath
	_ = pruneCmd.Run()

	// Try creating worktree with a new branch
	cmd := exec.Command("git", "worktree", "add", worktreePath, "-b", branchName)
	cmd.Dir = projectPath
	output, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(string(output), "already exists") {
			// Stale branch from a previous run — delete it and retry with -b
			// so the new branch starts from current HEAD (not the old commit).
			log.Printf("[worktree] Branch %s already exists — deleting stale branch and recreating from HEAD", branchName)
			delCmd := exec.Command("git", "branch", "-D", branchName)
			delCmd.Dir = projectPath
			if delOut, delErr := delCmd.CombinedOutput(); delErr != nil {
				return "", fmt.Errorf("failed to delete stale branch %s: %s: %w", branchName, strings.TrimSpace(string(delOut)), delErr)
			}
			cmd = exec.Command("git", "worktree", "add", worktreePath, "-b", branchName)
			cmd.Dir = projectPath
			if retryOutput, retryErr := cmd.CombinedOutput(); retryErr != nil {
				return "", fmt.Errorf("failed to create worktree after branch delete: %s: %w", string(retryOutput), retryErr)
			}
		} else {
			return "", fmt.Errorf("failed to create worktree: %s: %w", string(output), err)
		}
	}

	return worktreePath, nil
}

// MergeWorktree merges the worktree branch into the current branch using --no-ff.
// Must be run from the project root (main worktree).
// Returns (true, nil) if merge succeeded, (false, nil) if no file differences, or (false, err) on failure.
func MergeWorktree(projectPath string, taskNumber int) (bool, error) {
	ws := config.TaskWorkspace(projectPath, taskNumber)
	return MergeBranch(projectPath, ws.Branch, ws.Path)
}

// MergeBranch merges branchName into the branch checked out at projectPath
// using --no-ff, after committing anything left uncommitted in worktreePath.
// Same return contract as MergeWorktree.
//
// The user may be working in that checkout. Git refuses a merge that would
// touch a file they are editing and leaves other edits alone, so nothing here
// may reset or clean it.
func MergeBranch(projectPath, branchName, worktreePath string) (bool, error) {

	// A merge the user has open is theirs to conclude: ours would fail, and
	// cleaning up after it would abort theirs.
	if gitRun(projectPath, "rev-parse", "--verify", "--quiet", "MERGE_HEAD") == nil {
		return false, fmt.Errorf("the project checkout has a merge in progress")
	}

	// Safety net: some agents (notably Codex) sometimes mark a task done
	// without running `git commit`. Stage and commit any uncommitted work
	// in the worktree before the diff check so the edits aren't discarded
	// when the branch gets auto-deleted.
	autoCommitUncommittedChanges(worktreePath, branchName)

	// Detect current branch — merge target is always the checked-out branch
	revParse := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD")
	revParse.Dir = projectPath
	currentBranchOut, err := revParse.Output()
	if err != nil {
		return false, fmt.Errorf("failed to determine current branch: %w", err)
	}
	targetBranch := strings.TrimSpace(string(currentBranchOut))

	// Log branch positions for debugging
	mainHead := exec.Command("git", "rev-parse", "--short", targetBranch)
	mainHead.Dir = projectPath
	if out, mainErr := mainHead.Output(); mainErr == nil {
		log.Printf("[merge] %s HEAD: %s", targetBranch, strings.TrimSpace(string(out)))
	}
	branchHead := exec.Command("git", "rev-parse", "--short", branchName)
	branchHead.Dir = projectPath
	if out, branchErr := branchHead.Output(); branchErr == nil {
		log.Printf("[merge] %s HEAD: %s", branchName, strings.TrimSpace(string(out)))
	}

	// Check for actual content differences (not just commit ancestry).
	// git diff --stat catches changes even after cherry-picks/rebases where
	// git log main..branch would incorrectly report no new commits.
	diffCheck := exec.Command("git", "diff", "--stat", targetBranch, branchName)
	diffCheck.Dir = projectPath
	diffOutput, err := diffCheck.Output()
	if err != nil {
		return false, fmt.Errorf("failed to check branch diff: %w", err)
	}
	if strings.TrimSpace(string(diffOutput)) == "" {
		log.Printf("[merge] Branch %s has no file differences vs %s — nothing to merge", branchName, targetBranch)
		return false, nil
	}

	log.Printf("[merge] Branch %s has changes:\n%s", branchName, strings.TrimSpace(string(diffOutput)))

	// Merge with --no-ff
	merge := exec.Command("git", "merge", "--no-ff", branchName, "-m",
		fmt.Sprintf("Merge %s", branchName))
	merge.Dir = projectPath
	if output, err := merge.CombinedOutput(); err != nil {
		// Take back a merge that stopped halfway. One that git refused to
		// start, to protect uncommitted edits, left nothing to take back.
		if gitRun(projectPath, "rev-parse", "--verify", "--quiet", "MERGE_HEAD") == nil {
			if abortOut, abortErr := gitCombined(projectPath, "merge", "--abort"); abortErr != nil {
				log.Printf("[merge] Warning: git merge --abort failed: %s", abortOut)
			} else {
				log.Printf("[merge] Aborted failed merge — working directory restored")
			}
		}
		return false, fmt.Errorf("merge failed: %s: %w", strings.TrimSpace(string(output)), err)
	}

	// Verify merge landed
	verify := exec.Command("git", "log", "--oneline", "-1")
	verify.Dir = projectPath
	if out, err := verify.Output(); err == nil {
		log.Printf("[merge] HEAD after merge: %s", strings.TrimSpace(string(out)))
	}

	return true, nil
}

// RemoveWorktree removes the worktree directory and deletes the branch.
// If merged is true, force-deletes the branch (-D). Otherwise uses safe delete (-d)
// which refuses if the branch has unmerged changes, preserving work.
func RemoveWorktree(projectPath string, taskNumber int, merged bool) error {
	ws := config.TaskWorkspace(projectPath, taskNumber)
	mode := BranchDeleteSafe
	if merged {
		mode = BranchDeleteForce
	}
	return RemoveWorkspace(projectPath, ws.Branch, ws.Path, mode)
}

// BranchDeleteMode says what RemoveWorkspace does with the branch once the
// worktree directory is gone.
type BranchDeleteMode int

// Branch delete modes.
const (
	BranchKeep        BranchDeleteMode = iota // leave the branch
	BranchDeleteSafe                          // git branch -d (refuses unmerged work)
	BranchDeleteForce                         // git branch -D
)

// RemoveWorkspace removes a worktree directory and then keeps or deletes its
// branch according to mode.
func RemoveWorkspace(projectPath, branchName, worktreePath string, mode BranchDeleteMode) error {
	merged := mode == BranchDeleteForce

	// Remove worktree (unregisters + removes directory)
	// Use --force to handle untracked files (build artifacts, node_modules, etc.)
	remove := exec.Command("git", "worktree", "remove", "--force", worktreePath)
	remove.Dir = projectPath
	if output, err := remove.CombinedOutput(); err != nil {
		outStr := string(output)
		log.Printf("[worktree] git worktree remove failed: %s", strings.TrimSpace(outStr))

		// Prune stale worktree tracking
		prune := exec.Command("git", "worktree", "prune")
		prune.Dir = projectPath
		_ = prune.Run()

		// Fallback: force-remove the directory if it still exists
		if _, statErr := os.Stat(worktreePath); statErr == nil {
			log.Printf("[worktree] Fallback: removing directory %s", worktreePath)
			if rmErr := os.RemoveAll(worktreePath); rmErr != nil {
				log.Printf("[worktree] Failed to remove directory: %v", rmErr)
			}
			// Prune again after manual removal
			prune2 := exec.Command("git", "worktree", "prune")
			prune2.Dir = projectPath
			_ = prune2.Run()
		}
	}

	if mode == BranchKeep {
		log.Printf("[worktree] Kept branch %s", branchName)
		return nil
	}

	// Delete branch: use -D (force) only if merge succeeded, otherwise -d (safe)
	// which refuses to delete branches with unmerged changes.
	deleteFlag := "-d"
	if merged {
		deleteFlag = "-D"
	}
	deleteBranch := exec.Command("git", "branch", deleteFlag, branchName)
	deleteBranch.Dir = projectPath
	if output, err := deleteBranch.CombinedOutput(); err != nil {
		if merged {
			log.Printf("[worktree] Branch delete failed for %s: %s", branchName, strings.TrimSpace(string(output)))
		} else {
			log.Printf("[worktree] WARNING: Branch %s has unmerged changes, keeping branch for safety", branchName)
		}
	} else {
		log.Printf("[worktree] Deleted branch %s", branchName)
	}

	return nil
}

// CommitDirtyMain stages and commits any uncommitted changes in the main
// worktree before a task-scoped agent mode starts. A dirty main tree causes
// the subsequent auto-merge (when the agent finishes a task) to fail with
// "your local changes would be overwritten by merge", which in turn kills
// run-all/wildfire chaining silently. Committing the user's in-flight edits
// locally is a safer default than stashing (no surprise restore step) and
// than blocking the run (the user already said "go").
func CommitDirtyMain(projectPath string) error {
	status := exec.Command("git", "status", "--porcelain")
	status.Dir = projectPath
	out, err := status.Output()
	if err != nil {
		return fmt.Errorf("git status failed: %w", err)
	}
	if len(strings.TrimSpace(string(out))) == 0 {
		return nil
	}

	log.Printf("[pre-run] main has uncommitted changes — auto-committing before agent start:\n%s",
		strings.TrimSpace(string(out)))

	add := exec.Command("git", "add", "-A")
	add.Dir = projectPath
	if addOut, addErr := add.CombinedOutput(); addErr != nil {
		return fmt.Errorf("git add -A failed: %s: %w", strings.TrimSpace(string(addOut)), addErr)
	}

	commit := exec.Command("git", "commit",
		"-m", "Watchfire: auto-commit uncommitted changes before agent run",
		"--no-verify",
	)
	commit.Dir = projectPath
	if cOut, cErr := commit.CombinedOutput(); cErr != nil {
		return fmt.Errorf("git commit failed: %s: %w", strings.TrimSpace(string(cOut)), cErr)
	}
	log.Printf("[pre-run] captured uncommitted changes on main")
	return nil
}

// autoCommitUncommittedChanges stages and commits any uncommitted work in the
// worktree. Without this, an agent that edits files but forgets to run
// `git commit` before marking a task done would have all its work silently
// discarded when MergeWorktree sees no diff on the branch and the branch
// gets auto-deleted afterwards. Observed with Codex; harmless for agents
// that already commit (git status --porcelain comes back empty).
func autoCommitUncommittedChanges(worktreePath, branchName string) {
	if _, err := os.Stat(worktreePath); err != nil {
		return
	}

	status := exec.Command("git", "status", "--porcelain")
	status.Dir = worktreePath
	out, err := status.Output()
	if err != nil {
		log.Printf("[merge] auto-commit: git status in %s failed: %v", worktreePath, err)
		return
	}
	if len(strings.TrimSpace(string(out))) == 0 {
		return
	}

	log.Printf("[merge] auto-commit: %s has uncommitted changes — staging and committing before merge:\n%s",
		branchName, strings.TrimSpace(string(out)))

	add := exec.Command("git", "add", "-A")
	add.Dir = worktreePath
	if addOut, addErr := add.CombinedOutput(); addErr != nil {
		log.Printf("[merge] auto-commit: git add failed: %s", strings.TrimSpace(string(addOut)))
		return
	}

	commit := exec.Command("git", "commit",
		"-m", fmt.Sprintf("Watchfire: auto-commit uncommitted changes from %s", branchName),
		"--no-verify",
	)
	commit.Dir = worktreePath
	if cOut, cErr := commit.CombinedOutput(); cErr != nil {
		log.Printf("[merge] auto-commit: git commit failed: %s", strings.TrimSpace(string(cOut)))
		return
	}
	log.Printf("[merge] auto-commit: captured uncommitted changes on %s", branchName)
}
