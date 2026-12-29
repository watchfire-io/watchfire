//go:build !windows

package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/oauth"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

// inbound starts a daemon whose inbound settings were saved the way the apps
// save them: over the authenticated API. The secrets stay out of the system's
// keychain.
func inbound(t *testing.T, cfg *pb.InboundConfig) (*e2e, pb.IntegrationsServiceClient, string) {
	t.Helper()
	config.SetSecretStoreForTest(&memSecretStoreAdapter{inner: newMemSecretStore()})
	t.Cleanup(func() { config.SetSecretStoreForTest(nil) })
	e := newE2E(t)
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg.ListenAddr = probe.Addr().String()
	_ = probe.Close()
	if _, err := pb.NewIntegrationsServiceClient(e.conn).SaveInboundConfig(e.ctx(), &pb.SaveInboundConfigRequest{Config: cfg}); err != nil {
		t.Fatal(err)
	}
	e.stopDaemon()
	e.startDaemon()
	client := pb.NewIntegrationsServiceClient(e.conn)
	e.waitFor("the inbound server", 10*time.Second, func() bool {
		st, err := client.GetInboundStatus(e.ctx(), &pb.GetInboundStatusRequest{})
		return err == nil && st.Listening
	})
	return e, client, "http://" + cfg.ListenAddr
}

// A merge reported by each Git host completes the task it belongs to, also
// when the branch has the name v11 gives it, and only with the right secret.
func TestE2EGitHostWebhooks(t *testing.T) {
	const secret = "webhook-secret"
	e, _, base := inbound(t, &pb.InboundConfig{GithubSecret: secret, GitlabSecret: secret, BitbucketSecret: secret})
	id, dir := e.project("hooks", nil, false)
	e.git(dir, "remote", "add", "origin", "https://git.example.com/team/hooks.git")

	sign := func(key, body string) string {
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write([]byte(body))
		return "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}
	hosts := []struct {
		name, route, body string
		headers           func(key, body string) map[string]string
	}{
		{
			"github", "/echo/github/webhook",
			`{"action":"closed","pull_request":{"merged":true,"html_url":"https://git.example.com/team/hooks/pull/1","head":{"ref":"%s"}},"repository":{"full_name":"team/hooks","html_url":"https://git.example.com/team/hooks","clone_url":"https://git.example.com/team/hooks.git"}}`,
			func(k, b string) map[string]string {
				return map[string]string{"X-GitHub-Event": "pull_request", "X-Hub-Signature-256": sign(k, b)}
			},
		},
		{
			"gitlab", "/echo/gitlab/webhook",
			`{"object_kind":"merge_request","object_attributes":{"action":"merge","state":"merged","source_branch":"%s","target_branch":"main"},"project":{"web_url":"https://git.example.com/team/hooks","git_http_url":"https://git.example.com/team/hooks.git"}}`,
			func(k, _ string) map[string]string {
				return map[string]string{"X-Gitlab-Event": "Merge Request Hook", "X-Gitlab-Token": k}
			},
		},
		{
			"bitbucket", "/echo/bitbucket/webhook",
			`{"pullrequest":{"state":"MERGED","source":{"branch":{"name":"%s"}}},"repository":{"full_name":"team/hooks","links":{"html":{"href":"https://git.example.com/team/hooks"}}}}`,
			func(k, b string) map[string]string {
				return map[string]string{"X-Event-Key": "pullrequest:fulfilled", "X-Hub-Signature": sign(k, b)}
			},
		},
	}
	for i, h := range hosts {
		for _, branch := range []string{"", "feature/%d-named-by-the-project"} {
			n := e.readyTask(id, fmt.Sprintf("%s %d", h.name, i))
			name := config.LegacyBranch(int(n))
			if branch != "" {
				name = fmt.Sprintf(branch, n)
				task, err := config.LoadTask(dir, int(n))
				if err != nil {
					t.Fatal(err)
				}
				task.Branch = name
				if err := config.SaveTask(dir, task); err != nil {
					t.Fatal(err)
				}
			}
			body := fmt.Sprintf(h.body, name)
			post := func(key, delivery string) int {
				req, _ := http.NewRequestWithContext(e.ctx(), http.MethodPost, base+h.route, strings.NewReader(body))
				for k, v := range h.headers(key, body) {
					req.Header.Set(k, v)
				}
				for _, k := range []string{"X-GitHub-Delivery", "X-Gitlab-Event-UUID", "X-Request-UUID"} {
					req.Header.Set(k, fmt.Sprintf("%s-%d", delivery, n))
				}
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				_ = resp.Body.Close()
				return resp.StatusCode
			}
			if code := post("wrong", "a"); code != http.StatusUnauthorized {
				t.Errorf("%s with a wrong secret: %d", h.name, code)
			}
			if got := e.task(id, n); got.Status != string(models.TaskStatusReady) {
				t.Fatalf("%s: an unsigned delivery changed the task to %s", h.name, got.Status)
			}
			if code := post(secret, "b"); code != http.StatusOK {
				t.Errorf("%s: %d", h.name, code)
			}
			if got := e.task(id, n); got.Status != string(models.TaskStatusDone) || !got.GetSuccess() {
				t.Errorf("%s: branch %s: task is %s", h.name, name, got.Status)
			}
		}
	}
}

// Connecting Slack from Settings: the browser comes back to the inbound
// server without the daemon's token, and the app reads the result with it.
func TestE2EOAuthWithTheDaemonsLogin(t *testing.T) {
	slack := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true,"access_token":"xoxb-1","user":"watchfire-bot","bot_user_id":"U7","team":{"id":"T7","name":"Team"}}`))
	}))
	defer slack.Close()
	token, auth, open := oauth.SlackTokenURL, oauth.SlackAuthTestURL, oauth.BrowserOpener
	oauth.SlackTokenURL, oauth.SlackAuthTestURL = slack.URL, slack.URL
	oauth.BrowserOpener = func(string) error { return nil }
	t.Cleanup(func() { oauth.SlackTokenURL, oauth.SlackAuthTestURL, oauth.BrowserOpener = token, auth, open })

	e, client, _ := inbound(t, &pb.InboundConfig{SlackClientId: "CLIENT", SlackClientSecret: "SECRET"})
	begin, err := client.BeginOAuth(e.ctx(), &pb.BeginOAuthRequest{Provider: pb.OAuthProvider_OAUTH_PROVIDER_SLACK})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(e.ctx(), http.MethodGet, begin.RedirectUri+"?code=C&state="+begin.State, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	e.waitFor("Slack to be connected", 10*time.Second, func() bool {
		st, err := client.GetOAuthStatus(e.ctx(), &pb.GetOAuthStatusRequest{Provider: pb.OAuthProvider_OAUTH_PROVIDER_SLACK})
		return err == nil && st.State == pb.OAuthState_OAUTH_STATE_CONNECTED
	})
}
