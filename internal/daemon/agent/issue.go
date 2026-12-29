package agent

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// AgentIssueType identifies the type of issue detected.
type AgentIssueType string

// AgentIssueType values.
const (
	AgentIssueNone        AgentIssueType = ""
	AgentIssueAuth        AgentIssueType = "auth_required"
	AgentIssueRateLimit   AgentIssueType = "rate_limited"
	AgentIssueTrustDialog AgentIssueType = "trust_dialog"
	// AgentIssueSandboxDenied is raised at StartAgent preflight when the
	// project path sits inside a sandbox-denied root (e.g. ~/Desktop) — the
	// agent is never spawned; see sandbox_preflight.go and issue #17.
	AgentIssueSandboxDenied AgentIssueType = "sandbox_denied"
	// AgentIssueInputRequired is raised while a Claude Code session is parked
	// on an interactive approval/question dialog (tool permission, plan
	// approval, AskUserQuestion) and cleared when the dialog leaves the
	// screen. Message carries the prompt text; Options the ordered option
	// labels. The daemon never answers it — see inputdialog.go.
	AgentIssueInputRequired AgentIssueType = "input_required"
)

// AgentIssue represents a detected issue with the agent.
type AgentIssue struct {
	Type          AgentIssueType
	DetectedAt    time.Time
	Message       string     // Original error message, or the dialog prompt (input_required)
	ResetAt       *time.Time // Parsed reset time (rate limits)
	CooldownUntil *time.Time // When to auto-resume
	Options       []string   // Ordered option labels of the dialog (input_required only)
	// Prompt is the dialog's question plus its context (the command, diff or
	// plan under approval) WITHOUT the option list — Message carries both
	// flattened for plain-text consumers; clients that render the options
	// themselves (Telegram's inline buttons) read Prompt + Options +
	// OptionDetails. input_required only.
	Prompt string
	// OptionDetails is the secondary text under each option (AskUserQuestion
	// descriptions), parallel to Options; empty when the dialog has none.
	OptionDetails []string
}

// Pattern detection for auth errors.
//
// These must match the SHAPE of a provider auth error, not a bare domain
// phrase. The detector scans the agent's entire PTY scrollback — including
// source code, comments, and task prompts the agent prints — so loose
// patterns like `invalid.*token` or `token.*expired` produced false halts:
// any project whose code mentions tokens would trip them. Each pattern now
// requires error framing (an HTTP 401, the literal `authentication_error`,
// an OAuth/API-key qualifier, or the `/login` remediation hint).
var authPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bAPI Error:\s*401\b`),
	regexp.MustCompile(`(?i)\b401\b[^\n]*\b(unauthorized|authentication_error)\b`),
	regexp.MustCompile(`(?i)authentication_error`),
	regexp.MustCompile(`(?i)OAuth token (has )?expired`),
	regexp.MustCompile(`(?i)please run /login`),
	regexp.MustCompile(`(?i)invalid\s+(api[ _-]?key|access[ _-]?token|bearer token)`),
	regexp.MustCompile(`(?i)\b(api[ _-]?key|access[ _-]?token)\b[^\n]*\b(invalid|expired|revoked)\b`),
}

// Pattern detection for rate limits.
//
// Same rationale as authPatterns: the old bare `rate limit` / `too many
// requests` substrings matched ordinary output (e.g. a project's own
// rate-limiting code or a task titled "rate limiting, backoff"), silently
// halting the wildfire chain. Detection now requires the provider's own
// error shape — Claude Code's "you've hit your limit" banner, an explicit
// "usage/rate limit reached|exceeded", or an HTTP 429.
var rateLimitPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)you'?ve hit your (usage |rate )?limit`),
	regexp.MustCompile(`(?i)\b(usage|rate) limit (reached|exceeded)\b`),
	regexp.MustCompile(`(?i)\bAPI Error:\s*429\b`),
	regexp.MustCompile(`(?i)\b429\b[^\n]*\b(too many requests|rate ?limit)\b`),
}

// rateLimitResetPattern extracts reset time from rate limit messages
var rateLimitResetPattern = regexp.MustCompile(`(?i)(?:resets?|try again)\s+(?:at\s+)?(\d+(?::\d+)?(?:\s*(?:am|pm))?)\s*(?:\(([^)]+)\))?`)

// DetectAuthError checks if a line contains an authentication error.
func DetectAuthError(line string) bool {
	for _, pattern := range authPatterns {
		if pattern.MatchString(line) {
			return true
		}
	}
	return false
}

// DetectRateLimit checks if a line contains a rate limit error.
// Returns whether a rate limit was detected and the parsed reset time if available.
func DetectRateLimit(line string) (detected bool, resetTime *time.Time) {
	for _, pattern := range rateLimitPatterns {
		if pattern.MatchString(line) {
			detected = true
			// Try to extract reset time
			if matches := rateLimitResetPattern.FindStringSubmatch(line); len(matches) >= 2 {
				resetTime = ParseResetTime(matches[1], matches[2])
			}
			return
		}
	}
	return false, nil
}

// ParseResetTime parses a reset time string like "4am" or "4:00 PM" with optional timezone.
// Returns nil if parsing fails.
func ParseResetTime(timeStr, tzStr string) *time.Time {
	if timeStr == "" {
		return nil
	}

	timeStr = strings.TrimSpace(timeStr)
	tzStr = strings.TrimSpace(tzStr)

	// Determine location
	loc := time.Local
	if tzStr != "" {
		// Try to parse as timezone location
		if parsedLoc, err := time.LoadLocation(tzStr); err == nil {
			loc = parsedLoc
		} else {
			// Try common timezone abbreviations/city names
			tzMappings := map[string]string{
				"Europe/Lisbon": "Europe/Lisbon",
				"Lisbon":        "Europe/Lisbon",
				"PT":            "America/Los_Angeles",
				"PST":           "America/Los_Angeles",
				"PDT":           "America/Los_Angeles",
				"EST":           "America/New_York",
				"EDT":           "America/New_York",
				"UTC":           "UTC",
				"GMT":           "UTC",
			}
			if mappedTz, ok := tzMappings[tzStr]; ok {
				if parsedLoc, err := time.LoadLocation(mappedTz); err == nil {
					loc = parsedLoc
				}
			}
		}
	}

	now := time.Now().In(loc)

	// Try various time formats
	formats := []string{
		"3pm",
		"3:04pm",
		"3PM",
		"3:04PM",
		"3 pm",
		"3:04 pm",
		"15:04",
		"15",
	}

	timeStr = strings.ToLower(timeStr)

	for _, format := range formats {
		if t, err := time.ParseInLocation(format, timeStr, loc); err == nil {
			// Construct full datetime using today's date
			result := time.Date(
				now.Year(), now.Month(), now.Day(),
				t.Hour(), t.Minute(), 0, 0, loc,
			)
			// If the time is before now, it's probably tomorrow
			if result.Before(now) {
				result = result.Add(24 * time.Hour)
			}
			return &result
		}
	}

	// Try parsing just hours (e.g., "4")
	if hours, err := strconv.Atoi(timeStr); err == nil && hours >= 0 && hours <= 23 {
		result := time.Date(
			now.Year(), now.Month(), now.Day(),
			hours, 0, 0, 0, loc,
		)
		if result.Before(now) {
			result = result.Add(24 * time.Hour)
		}
		return &result
	}

	return nil
}

// DetectIssue checks a line for any known issues and returns an AgentIssue if found.
func DetectIssue(line string) *AgentIssue {
	// Check auth errors first (more critical)
	if DetectAuthError(line) {
		return &AgentIssue{
			Type:       AgentIssueAuth,
			DetectedAt: time.Now(),
			Message:    line,
		}
	}

	// Check rate limits
	if detected, resetTime := DetectRateLimit(line); detected {
		issue := &AgentIssue{
			Type:       AgentIssueRateLimit,
			DetectedAt: time.Now(),
			Message:    line,
			ResetAt:    resetTime,
		}
		// Set cooldown until reset time if available
		if resetTime != nil {
			issue.CooldownUntil = resetTime
		}
		return issue
	}

	return nil
}
