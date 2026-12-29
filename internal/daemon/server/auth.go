package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"net/url"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// The daemon can start agents that run commands, so reaching its port must
// not be enough to use it. Three layers, each sufficient against a different
// caller:
//
//   - it listens on loopback only (other machines),
//   - every call carries a token from daemon.yaml, readable by the owner only
//     (other users on this machine, and any web page),
//   - browser requests must come from the app's own origin and address the
//     daemon by a loopback name (web pages, including DNS rebinding).

// loopbackHost is the only address the daemon listens on.
const loopbackHost = "127.0.0.1"

// appOrigin is the origin of the packaged desktop app's renderer.
const appOrigin = "app://renderer"

func newAccessToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// authServerOptions enforces the token on every method of every service,
// including ones added later.
func authServerOptions(token string, changes *changeHub) []grpc.ServerOption {
	return []grpc.ServerOption{
		grpc.ChainUnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			if err := checkToken(ctx, token); err != nil {
				return nil, err
			}
			out, err := handler(ctx, req)
			if err == nil {
				changes.publishCall(info.FullMethod)
			}
			return out, err
		}),
		grpc.ChainStreamInterceptor(func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
			if err := checkToken(ss.Context(), token); err != nil {
				return err
			}
			return handler(srv, ss)
		}),
	}
}

func checkToken(ctx context.Context, token string) error {
	md, _ := metadata.FromIncomingContext(ctx)
	for _, v := range md.Get("authorization") {
		got, ok := strings.CutPrefix(v, "Bearer ")
		if ok && token != "" && subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1 {
			return nil
		}
	}
	return status.Error(codes.Unauthenticated,
		"the Watchfire daemon did not accept this client — if Watchfire was just updated, restart the app, CLI or MCP client that is connecting")
}

// allowedOrigin reports whether a browser origin may call the daemon: the
// packaged app, or a page served from this machine (the GUI's dev server).
func allowedOrigin(origin string) bool {
	if origin == appOrigin {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	return isLoopbackName(u.Hostname())
}

// localOnly refuses requests that address the daemon by a non-loopback name
// or come from a foreign origin, before any gRPC handling.
func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if !isLoopbackName(strings.Trim(host, "[]")) && !isStreamName(host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && !allowedOrigin(origin) {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isStreamName accepts the names the app gives its streams, s1.localhost and
// so on (see gui lib/grpc-client.ts). Browsers resolve every name under
// localhost to this computer without asking a DNS server (RFC 6761), so such
// a name cannot be pointed here from outside.
func isStreamName(host string) bool {
	return strings.HasSuffix(strings.ToLower(host), ".localhost")
}

func isLoopbackName(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
