// Package daemonclient is the one way Go clients (CLI, TUI, MCP server)
// connect to the daemon: it knows where the daemon listens and sends the
// access token with every call.
package daemonclient

import (
	"context"
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/watchfire-io/watchfire/internal/models"
)

// Dial returns a connection to the daemon described by info. Like
// grpc.NewClient it does not wait for the connection to be made.
func Dial(info *models.DaemonInfo) (*grpc.ClientConn, error) {
	opts := []grpc.DialOption{grpc.WithTransportCredentials(insecure.NewCredentials())}
	// A pre-v12 daemon writes no token and expects none.
	if info.Token != "" {
		opts = append(opts, grpc.WithPerRPCCredentials(bearer(info.Token)))
	}
	return grpc.NewClient(fmt.Sprintf("%s:%d", info.Host, info.Port), opts...)
}

type bearer string

func (b bearer) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return map[string]string{"authorization": "Bearer " + string(b)}, nil
}

// RequireTransportSecurity is false: the daemon listens on loopback only and
// speaks cleartext HTTP/2.
func (bearer) RequireTransportSecurity() bool { return false }
