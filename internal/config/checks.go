package config

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/watchfire-io/watchfire/internal/models"
)

// ChecksFileSuffix is the on-disk suffix of a task's verification result, a
// sibling of its task file like the metrics are.
const ChecksFileSuffix = ".checks.yaml"

// ChecksFile returns the path of a task's verification result.
func ChecksFile(projectPath string, taskNumber int) string {
	return filepath.Join(ProjectTasksDir(projectPath), formatTaskNumber(taskNumber)+ChecksFileSuffix)
}

// SaveVerifyResult stores a task's verification result.
func SaveVerifyResult(projectPath string, r *models.VerifyResult) error {
	if r == nil || r.TaskNumber <= 0 {
		return fmt.Errorf("invalid verification result")
	}
	return SaveYAML(ChecksFile(projectPath, r.TaskNumber), r)
}

// RemoveVerifyResult forgets a task's verification result.
func RemoveVerifyResult(projectPath string, taskNumber int) error {
	err := os.Remove(ChecksFile(projectPath, taskNumber))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// LoadVerifyResult returns a task's verification result, or nil when it was
// never verified.
func LoadVerifyResult(projectPath string, taskNumber int) (*models.VerifyResult, error) {
	path := ChecksFile(projectPath, taskNumber)
	if !FileExists(path) {
		return nil, nil
	}
	var r models.VerifyResult
	if err := LoadYAML(path, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// approvedChecksFile records the checks last set through Watchfire (app, CLI,
// TUI) for a project. It lives outside the project, where a sandboxed agent
// cannot write, so a run can tell the user's change from an agent's.
func approvedChecksFile(projectID string) (string, error) {
	dir, err := GlobalDir()
	if err != nil {
		return "", err
	}
	if projectID == "" || strings.ContainsAny(projectID, `/\`) {
		return "", fmt.Errorf("invalid project id %q", projectID)
	}
	return filepath.Join(dir, "approved-checks", projectID), nil
}

func checksDigest(c models.ProjectChecks) string {
	data, _ := yaml.Marshal(c)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ApproveChecks records c as set by the user.
func ApproveChecks(projectID string, c models.ProjectChecks) error {
	path, err := approvedChecksFile(projectID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(checksDigest(c)), 0o600)
}

// ChecksApproved reports whether c is what the user last set through Watchfire.
func ChecksApproved(projectID string, c models.ProjectChecks) bool {
	path, err := approvedChecksFile(projectID)
	if err != nil {
		return false
	}
	data, err := os.ReadFile(path)
	return err == nil && string(data) == checksDigest(c)
}
