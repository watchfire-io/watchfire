package agent

import (
	"strings"

	"github.com/watchfire-io/watchfire/internal/daemon/agent/backend"
)

// Newer versions of Claude Code and Codex ask "Trust this folder?" before the
// first session in a folder. Claude Code preselects "No, exit", so that saying
// yes is a decision; it is the user's, and Watchfire does not take it. It
// shows the session as waiting for them instead. (trustdialog.go accepts the
// older dialogs, whose preselected answer was yes.)

// detectTrustQuestion recognizes the question on the current screen: the
// question at the start of a line, and below it the two answers.
func detectTrustQuestion(backendName string, lines []string) *inputDialog {
	var agentName string
	var answers []string
	switch backendName {
	case backend.ClaudeBackendName:
		agentName, answers = "Claude Code", []string{"no,exit", "yes,itrustthisfolder"}
	case backend.CodexBackendName:
		agentName, answers = "Codex", []string{"trustandcontinue"}
	default:
		return nil
	}
	asked := false
	found := 0
	for _, line := range lines {
		norm := strings.TrimLeft(normalizeTrustLine(line), "›12.")
		if strings.HasPrefix(norm, "trustthisfolder?") {
			asked, found = true, 0
			continue
		}
		if !asked {
			continue
		}
		for _, a := range answers {
			if norm == a {
				found++
			}
		}
	}
	if !asked || found < len(answers) {
		return nil
	}
	return &inputDialog{Prompt: agentName + " asks whether you trust this folder. Answer in the terminal; it asks once per folder."}
}
