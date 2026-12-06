package server

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/agent"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

type branchService struct {
	pb.UnimplementedBranchServiceServer
}

func (s *branchService) ListBranches(_ context.Context, req *pb.ProjectId) (*pb.BranchList, error) {
	projectPath, err := getProjectPath(req.ProjectId)
	if err != nil {
		return nil, err
	}

	branches, err := listGitBranches(projectPath, req.ProjectId)
	if err != nil {
		return nil, err
	}
	return &pb.BranchList{Branches: branches}, nil
}

func (s *branchService) GetBranch(_ context.Context, req *pb.BranchId) (*pb.Branch, error) {
	projectPath, err := getProjectPath(req.ProjectId)
	if err != nil {
		return nil, err
	}

	branches, err := listGitBranches(projectPath, req.ProjectId)
	if err != nil {
		return nil, err
	}
	for _, b := range branches {
		if b.Name == req.BranchName {
			return b, nil
		}
	}
	return nil, fmt.Errorf("branch not found: %s", req.BranchName)
}

func (s *branchService) MergeBranch(_ context.Context, req *pb.MergeBranchRequest) (*pb.Branch, error) {
	projectPath, err := getProjectPath(req.ProjectId)
	if err != nil {
		return nil, err
	}

	taskNum, ws := branchWorkspace(projectPath, req.BranchName)
	merged, err := agent.MergeBranch(projectPath, ws.Branch, ws.Path)
	if err != nil {
		return nil, fmt.Errorf("merge failed: %w", err)
	}

	if req.DeleteAfterMerge && merged {
		_ = agent.RemoveWorkspace(projectPath, ws.Branch, ws.Path, agent.BranchDeleteForce)
		agent.SettleRemovedWorkspace(projectPath, taskNum)
	}

	status := "unmerged"
	if merged {
		status = "merged"
	}
	return &pb.Branch{
		Name:       req.BranchName,
		ProjectId:  req.ProjectId,
		TaskNumber: int32(taskNum),
		Status:     status,
	}, nil
}

func (s *branchService) DeleteBranch(_ context.Context, req *pb.BranchId) (*emptypb.Empty, error) {
	projectPath, err := getProjectPath(req.ProjectId)
	if err != nil {
		return nil, err
	}

	taskNum, ws := branchWorkspace(projectPath, req.BranchName)
	// `force=true` maps to `git branch -D` so unmerged branches still get
	// removed; default is the safe `-d` which preserves work.
	mode := agent.BranchDeleteSafe
	if req.Force {
		mode = agent.BranchDeleteForce
	}
	if err := agent.RemoveWorkspace(projectPath, ws.Branch, ws.Path, mode); err != nil {
		return nil, fmt.Errorf("failed to delete branch: %w", err)
	}
	// A task waiting for a finish choice on this branch has nothing left
	// to finish — close it instead of stranding it in the Sessions list.
	agent.SettleRemovedWorkspace(projectPath, taskNum)
	return &emptypb.Empty{}, nil
}

func (s *branchService) PruneBranches(_ context.Context, req *pb.ProjectId) (*pb.BranchList, error) {
	projectPath, err := getProjectPath(req.ProjectId)
	if err != nil {
		return nil, err
	}

	// Prune git worktrees first
	pruneCmd := exec.Command("git", "worktree", "prune")
	pruneCmd.Dir = projectPath
	_ = pruneCmd.Run()

	// Return remaining branches
	branches, err := listGitBranches(projectPath, req.ProjectId)
	if err != nil {
		return nil, err
	}
	return &pb.BranchList{Branches: branches}, nil
}

func (s *branchService) BulkMerge(_ context.Context, req *pb.BulkBranchRequest) (*pb.BranchList, error) {
	projectPath, err := getProjectPath(req.ProjectId)
	if err != nil {
		return nil, err
	}

	results := make([]*pb.Branch, 0, len(req.BranchNames))
	for _, branchName := range req.BranchNames {
		taskNum, ws := branchWorkspace(projectPath, branchName)
		merged, err := agent.MergeBranch(projectPath, ws.Branch, ws.Path)
		status := "unmerged"
		if err == nil && merged {
			status = "merged"
		}
		results = append(results, &pb.Branch{
			Name:       branchName,
			ProjectId:  req.ProjectId,
			TaskNumber: int32(taskNum),
			Status:     status,
		})
	}
	return &pb.BranchList{Branches: results}, nil
}

func (s *branchService) BulkDelete(_ context.Context, req *pb.BulkBranchRequest) (*emptypb.Empty, error) {
	projectPath, err := getProjectPath(req.ProjectId)
	if err != nil {
		return nil, err
	}

	for _, branchName := range req.BranchNames {
		taskNum, ws := branchWorkspace(projectPath, branchName)
		_ = agent.RemoveWorkspace(projectPath, ws.Branch, ws.Path, agent.BranchDeleteSafe)
		agent.SettleRemovedWorkspace(projectPath, taskNum)
	}
	return &emptypb.Empty{}, nil
}

// listGitBranches lists all watchfire/* branches for a project. Branches
// are returned sorted by branch-tip commit timestamp descending — newest
// first — so the TUI overlay's "most recent at top" requirement is met
// without having to re-sort downstream.
func listGitBranches(projectPath, projectID string) ([]*pb.Branch, error) {
	// `%(committerdate:unix)` is the portable git for-each-ref token for
	// the commit timestamp at the branch tip (seconds since epoch).
	// v11 — branches named by a project's branch_template live outside the
	// watchfire/ namespace; they are found through the name recorded on the
	// task and listed alongside.
	byBranch := tasksByBranch(projectPath)
	patterns := []string{"watchfire/*"}
	for name := range byBranch {
		if !strings.HasPrefix(name, "watchfire/") {
			patterns = append(patterns, name)
		}
	}
	args := append([]string{"branch", "--list"}, patterns...)
	args = append(args, "--format=%(refname:short)|%(committerdate:unix)")
	cmd := exec.Command("git", args...)
	cmd.Dir = projectPath
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to list branches: %w", err)
	}

	// Detect current branch for merge status checks
	currentBranch := "main"
	revCmd := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD")
	revCmd.Dir = projectPath
	if revOut, revErr := revCmd.Output(); revErr == nil {
		currentBranch = strings.TrimSpace(string(revOut))
	}

	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	branches := make([]*pb.Branch, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		name := line
		var ts int64
		if pipe := strings.IndexByte(line, '|'); pipe >= 0 {
			name = strings.TrimSpace(line[:pipe])
			if v, perr := strconv.ParseInt(strings.TrimSpace(line[pipe+1:]), 10, 64); perr == nil {
				ts = v
			}
		}

		taskNum, ws := branchWorkspaceFrom(projectPath, name, byBranch)
		status := branchMergeStatus(projectPath, name, currentBranch)
		worktreePath := ""
		wtPath := ws.Path
		if info, err := os.Stat(wtPath); err == nil && info.IsDir() {
			worktreePath = wtPath
		}

		branches = append(branches, &pb.Branch{
			Name:            name,
			ProjectId:       projectID,
			TaskNumber:      int32(taskNum),
			Status:          status,
			WorktreePath:    worktreePath,
			CommitTimestamp: ts,
		})
	}

	sort.SliceStable(branches, func(i, j int) bool {
		return branches[i].CommitTimestamp > branches[j].CommitTimestamp
	})
	return branches, nil
}

// tasksByBranch maps every branch name recorded on a task (v11 managed
// workspaces) to its task.
func tasksByBranch(projectPath string) map[string]*models.Task {
	out := map[string]*models.Task{}
	tasks, err := config.LoadAllTasks(projectPath)
	if err != nil {
		return out
	}
	for _, t := range tasks {
		if t.Branch != "" {
			out[t.Branch] = t
		}
	}
	return out
}

// branchWorkspace resolves a branch name to its task number and workspace.
// A branch recorded on a task wins; otherwise the v10 "watchfire/NNNN"
// convention applies (task number parsed from the name, worktree under
// .watchfire/worktrees/NNNN).
func branchWorkspace(projectPath, branchName string) (int, config.Workspace) {
	return branchWorkspaceFrom(projectPath, branchName, tasksByBranch(projectPath))
}

func branchWorkspaceFrom(projectPath, branchName string, byBranch map[string]*models.Task) (int, config.Workspace) {
	if t, ok := byBranch[branchName]; ok {
		return t.TaskNumber, config.WorkspaceOf(projectPath, t)
	}
	n := taskNumberFromBranch(branchName)
	return n, config.Workspace{Branch: branchName, Path: config.LegacyWorktreePath(projectPath, n)}
}

// taskNumberFromBranch extracts the task number from a "watchfire/NNNN" branch name.
func taskNumberFromBranch(branchName string) int {
	parts := strings.SplitN(branchName, "/", 2)
	if len(parts) != 2 {
		return 0
	}
	var num int
	_, _ = fmt.Sscanf(parts[1], "%d", &num)
	return num
}

// branchMergeStatus checks if a branch has been merged into the target branch.
func branchMergeStatus(projectPath, branchName, targetBranch string) string {
	cmd := exec.Command("git", "branch", "--merged", targetBranch, "--list", branchName)
	cmd.Dir = projectPath
	output, err := cmd.Output()
	if err != nil {
		return "unmerged"
	}
	if strings.TrimSpace(string(output)) != "" {
		return "merged"
	}

	taskNum, ws := branchWorkspace(projectPath, branchName)
	wtPath := ws.Path
	if _, err := os.Stat(wtPath); os.IsNotExist(err) {
		if _, taskErr := config.LoadTask(projectPath, taskNum); taskErr != nil {
			return "orphaned"
		}
	}
	return "unmerged"
}
