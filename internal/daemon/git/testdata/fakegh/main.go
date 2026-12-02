// Fakegh is a stand-in for the real `gh` CLI used by pr_test.go. The test
// binary writes the argv it received to FAKEGH_LOG and chooses its exit
// behaviour from FAKEGH_MODE so a single binary can drive the happy path,
// auth-failure, and api-failure cases.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

func main() {
	args := os.Args[1:]
	mode := os.Getenv("FAKEGH_MODE") // "", "unauthenticated", "api_fail"

	if logPath := os.Getenv("FAKEGH_LOG"); logPath != "" {
		f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err == nil {
			fmt.Fprintln(f, strings.Join(args, "\x1f"))
			_ = f.Close()
		}
	}

	if len(args) >= 2 && args[0] == "auth" && args[1] == "status" {
		if mode == "unauthenticated" {
			fmt.Fprintln(os.Stderr, "fakegh: not logged in")
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "fakegh: authenticated")
		os.Exit(0)
	}

	if len(args) >= 1 && args[0] == "api" {
		if mode == "api_fail" {
			fmt.Fprintln(os.Stderr, "fakegh: HTTP 422 unprocessable")
			os.Exit(1)
		}
		// v11 — issue endpoints, selected by the endpoint argument so the
		// pull-request default below is unchanged.
		for _, a := range args {
			switch {
			// v11 — pull request tracking. FAKEGH_PR picks the scenario.
			case strings.HasSuffix(a, "/check-runs"):
				switch os.Getenv("FAKEGH_PR") {
				case "failing":
					fmt.Println(`{"check_runs":[{"name":"unit tests","status":"completed","conclusion":"failure","html_url":"https://ci/1","output":{"title":"3 tests failed","summary":"x"}},{"name":"lint","status":"completed","conclusion":"success"}]}`)
				case "pending":
					fmt.Println(`{"check_runs":[{"name":"unit tests","status":"in_progress","conclusion":null},{"name":"lint","status":"completed","conclusion":"success"}]}`)
				case "nochecks":
					fmt.Println(`{"check_runs":[]}`)
				default:
					fmt.Println(`{"check_runs":[{"name":"unit tests","status":"completed","conclusion":"success"},{"name":"docs","status":"completed","conclusion":"skipped"}]}`)
				}
				os.Exit(0)
			case strings.HasSuffix(a, "/status") && strings.Contains(a, "/commits/"):
				if os.Getenv("FAKEGH_PR") == "failing" {
					fmt.Println(`{"statuses":[{"context":"buildkite/ci","state":"failure","description":"Build #12 failed","target_url":"https://bk/12"}]}`)
				} else if os.Getenv("FAKEGH_PR") == "nochecks" {
					fmt.Println(`{"statuses":[]}`)
				} else {
					fmt.Println(`{"statuses":[{"context":"buildkite/ci","state":"success","description":"ok"}]}`)
				}
				os.Exit(0)
			case strings.HasSuffix(a, "/reviews"):
				switch os.Getenv("FAKEGH_REVIEW") {
				case "changes":
					fmt.Println(`[{"state":"APPROVED","body":"","user":{"login":"bob"}},{"state":"CHANGES_REQUESTED","body":"Please add a test.","user":{"login":"alice"}},{"state":"COMMENTED","body":"nit","user":{"login":"alice"}}]`)
				case "approved":
					fmt.Println(`[{"state":"CHANGES_REQUESTED","body":"fix it","user":{"login":"alice"}},{"state":"APPROVED","body":"lgtm","user":{"login":"alice"}}]`)
				default:
					fmt.Println(`[]`)
				}
				os.Exit(0)
			case strings.Contains(a, "/pulls/") && strings.HasSuffix(a, "/comments"):
				fmt.Println(`[{"body":"This can be nil.","path":"src/a.go","line":12,"user":{"login":"alice"}},{"body":"  ","path":"src/b.go","line":1,"user":{"login":"bot"}}]`)
				os.Exit(0)
			case strings.Contains(a, "/pulls/") && !strings.HasSuffix(a, "/pulls"):
				switch os.Getenv("FAKEGH_PR") {
				case "merged":
					fmt.Println(`{"state":"closed","merged":true,"draft":false,"title":"T","head":{"sha":"abc123","ref":"fix/9-crash"}}`)
				case "closed":
					fmt.Println(`{"state":"closed","merged":false,"draft":false,"title":"T","head":{"sha":"abc123","ref":"fix/9-crash"}}`)
				case "draft":
					fmt.Println(`{"state":"open","merged":false,"draft":true,"title":"T","head":{"sha":"abc123","ref":"fix/9-crash"}}`)
				case "missing":
					fmt.Println(`{"message":"Not Found"}`)
				default:
					fmt.Println(`{"state":"open","merged":false,"draft":false,"title":"T","head":{"sha":"abc123","ref":"fix/9-crash"}}`)
				}
				os.Exit(0)
			case a == "search/issues":
				fmt.Println(`{"items":[` +
					`{"number":12,"title":"Crash on empty input","html_url":"https://github.com/owner/repo/issues/12","state":"open","body":"It crashes.","labels":[{"name":"bug"}],"assignees":[{"login":"me"}]},` +
					`{"number":13,"title":"A pull request","html_url":"https://github.com/owner/repo/pull/13","state":"open","body":"","pull_request":{"url":"x"}},` +
					`{"number":15,"title":"Add dark mode","html_url":"https://github.com/owner/repo/issues/15","state":"open","body":"Please.","labels":[],"assignees":[]}` +
					`]}`)
				os.Exit(0)
			case strings.HasSuffix(a, "/comments"):
				fmt.Println(`[{"body":"Happens on Linux too.","user":{"login":"alice"}},{"body":"","user":{"login":"bot"}}]`)
				os.Exit(0)
			case strings.Contains(a, "/issues/404"):
				fmt.Fprintln(os.Stderr, "fakegh: HTTP 404 Not Found")
				os.Exit(1)
			case strings.Contains(a, "/issues/13"):
				fmt.Println(`{"number":13,"title":"A pull request","html_url":"https://github.com/owner/repo/pull/13","state":"open","body":"","pull_request":{"url":"x"}}`)
				os.Exit(0)
			case strings.Contains(a, "/issues/"):
				n := a[strings.LastIndex(a, "/")+1:]
				fmt.Printf(`{"number":%s,"title":"Issue %s title","html_url":"https://github.com/owner/repo/issues/%s","state":"open","body":"Body of issue %s.","labels":[{"name":"bug"}],"assignees":[]}`+"\n", n, n, n, n)
				os.Exit(0)
			}
		}
		resp := map[string]any{
			"html_url": "https://github.com/owner/repo/pull/42",
			"number":   42,
		}
		out, _ := json.Marshal(resp)
		fmt.Println(string(out))
		os.Exit(0)
	}

	fmt.Fprintf(os.Stderr, "fakegh: unhandled args: %v\n", args)
	os.Exit(2)
}
