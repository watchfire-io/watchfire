package cli

import (
	"fmt"

	"google.golang.org/grpc"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemonclient"
)

// ConnectDaemon establishes a gRPC connection to the running daemon.
// Exported so other thin clients (e.g. internal/mcpserver) can reuse the
// CLI's connection logic instead of duplicating it.
func ConnectDaemon() (*grpc.ClientConn, error) {
	info, err := config.LoadDaemonInfo()
	if err != nil {
		return nil, fmt.Errorf("failed to load daemon info: %w", err)
	}
	if info == nil {
		return nil, fmt.Errorf("daemon not running")
	}

	conn, err := daemonclient.Dial(info)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to daemon: %w", err)
	}

	return conn, nil
}
