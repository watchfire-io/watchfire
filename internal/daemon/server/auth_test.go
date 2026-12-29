//go:build !windows

package server

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemonclient"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

func TestDaemonListensOnLoopbackOnly(t *testing.T) {
	e := newE2E(t)
	addr, ok := e.srv.listener.Addr().(*net.TCPAddr)
	if !ok || !addr.IP.IsLoopback() {
		t.Fatalf("daemon listens on %v, want loopback only", e.srv.listener.Addr())
	}
}

func TestDaemonRefusesCallsWithoutItsToken(t *testing.T) {
	e := newE2E(t)
	for name, token := range map[string]string{"none": "", "wrong": strings.Repeat("0", 64)} {
		t.Run(name, func(t *testing.T) {
			info := models.NewDaemonInfo("127.0.0.1", e.srv.Port(), os.Getpid())
			info.Token = token
			conn, err := daemonclient.Dial(info)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()

			_, err = pb.NewProjectServiceClient(conn).ListProjects(e.ctx(), &emptypb.Empty{})
			if status.Code(err) != codes.Unauthenticated {
				t.Errorf("unary call: got %v, want Unauthenticated", err)
			}
			stream, err := pb.NewDaemonServiceClient(conn).SubscribeFocusEvents(e.ctx(), &pb.SubscribeFocusEventsRequest{})
			if err == nil {
				_, err = stream.Recv()
			}
			if status.Code(err) != codes.Unauthenticated {
				t.Errorf("streaming call: got %v, want Unauthenticated", err)
			}
		})
	}
	if _, err := e.projects.ListProjects(e.ctx(), &emptypb.Empty{}); err != nil {
		t.Errorf("call with the token failed: %v", err)
	}
}

// The browser side, over real HTTP: a foreign page, a rebound host name, and
// the app itself with and without the token.
func TestDaemonBrowserRequests(t *testing.T) {
	e := newE2E(t)
	call := func(origin, host, token string) (httpStatus int, grpcStatus, allowOrigin string) {
		t.Helper()
		req, err := http.NewRequestWithContext(context.Background(), http.MethodPost,
			"http://"+e.srv.listener.Addr().String()+"/watchfire.ProjectService/ListProjects",
			strings.NewReader("\x00\x00\x00\x00\x00"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/grpc-web+proto")
		req.Header.Set("Origin", origin)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if host != "" {
			req.Host = host
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		// A call refused before it wrote a message carries its status in the
		// headers, a completed one in the body's trailer frame.
		st := resp.Header.Get("Grpc-Status")
		if st == "" {
			for _, line := range strings.Split(string(body), "\r\n") {
				if i := strings.Index(line, "grpc-status:"); i >= 0 {
					st = strings.TrimSpace(line[i+len("grpc-status:"):])
				}
			}
		}
		return resp.StatusCode, st, resp.Header.Get("Access-Control-Allow-Origin")
	}

	if code, _, _ := call("https://evil.example", "", e.srv.Token()); code != http.StatusForbidden {
		t.Errorf("foreign origin: HTTP %d, want 403", code)
	}
	if code, _, _ := call("null", "", e.srv.Token()); code != http.StatusForbidden {
		t.Errorf("opaque origin: HTTP %d, want 403", code)
	}
	if code, _, _ := call(appOrigin, "evil.example:80", e.srv.Token()); code != http.StatusForbidden {
		t.Errorf("rebound host: HTTP %d, want 403", code)
	}
	if code, st, _ := call(appOrigin, "", ""); code != http.StatusOK || st != "16" {
		t.Errorf("app without token: HTTP %d grpc-status %q, want 200 / 16", code, st)
	}
	if code, st, allow := call(appOrigin, "", e.srv.Token()); code != http.StatusOK || st != "0" || allow != appOrigin {
		t.Errorf("app with token: HTTP %d grpc-status %q allow-origin %q, want 200 / 0 / %s", code, st, allow, appOrigin)
	}
}

// The renderer sends the token as a custom header, so the browser asks first.
func TestDaemonAllowsAppPreflight(t *testing.T) {
	e := newE2E(t)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodOptions,
		"http://"+e.srv.listener.Addr().String()+"/watchfire.ProjectService/ListProjects", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", appOrigin)
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "authorization,content-type,x-grpc-web")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != appOrigin {
		t.Errorf("preflight allow-origin = %q, want %q", got, appOrigin)
	}
	if got := strings.ToLower(resp.Header.Get("Access-Control-Allow-Headers")); !strings.Contains(got, "authorization") {
		t.Errorf("preflight allow-headers = %q, want authorization in it", got)
	}
}

func TestAllowedOrigin(t *testing.T) {
	for origin, want := range map[string]bool{
		"app://renderer":            true,
		"http://localhost:5173":     true,
		"http://127.0.0.1:5173":     true,
		"http://[::1]:5173":         true,
		"":                          false,
		"null":                      false,
		"file://":                   false,
		"app://other":               false,
		"https://evil.example":      false,
		"http://localhost.evil.com": false,
		"http://other.localhost":    false,
		"http://192.168.1.20:5173":  false,
	} {
		if got := allowedOrigin(origin); got != want {
			t.Errorf("allowedOrigin(%q) = %v, want %v", origin, got, want)
		}
	}
}

func TestLocalOnlyAcceptsLoopbackHosts(t *testing.T) {
	h := localOnly(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for host, want := range map[string]int{
		"localhost:1234": http.StatusNoContent, "127.0.0.1:1234": http.StatusNoContent,
		"[::1]:1234": http.StatusNoContent, "localhost": http.StatusNoContent, "s1-2.localhost:1234": http.StatusNoContent, "localhost.evil.com:1234": http.StatusForbidden,
		"192.168.1.5:1234": http.StatusForbidden, "rebind.example:1234": http.StatusForbidden,
	} {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("Host %q: %d, want %d", host, w.Code, want)
		}
	}
}

func TestDaemonInfoIsPrivate(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	info := models.NewDaemonInfo("127.0.0.1", 1, os.Getpid())
	info.Token = "secret"
	if err := config.SaveDaemonInfo(info); err != nil {
		t.Fatal(err)
	}
	path, err := config.GlobalDaemonFile()
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("daemon.yaml mode = %v, want 0600", st.Mode().Perm())
	}
}
