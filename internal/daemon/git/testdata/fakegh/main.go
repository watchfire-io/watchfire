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
