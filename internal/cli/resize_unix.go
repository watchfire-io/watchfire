//go:build !windows

package cli

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/term"

	pb "github.com/watchfire-io/watchfire/proto"
)

// watchWindowResize handles SIGWINCH signals and sends resize requests.
func watchWindowResize(ctx context.Context, client pb.AgentServiceClient, projectID string) {
	sigwinchCh := make(chan os.Signal, 1)
	signal.Notify(sigwinchCh, syscall.SIGWINCH)
	for range sigwinchCh {
		cols, rows, err := term.GetSize(int(os.Stdin.Fd()))
		if err == nil {
			_, _ = client.Resize(ctx, &pb.ResizeRequest{
				ProjectId: projectID,
				Rows:      int32(rows),
				Cols:      int32(cols),
			})
		}
	}
}

// watchSessionResize is watchWindowResize for one session of a project
// (v11). An empty sessionID addresses the primary agent.
func watchSessionResize(ctx context.Context, client pb.AgentServiceClient, projectID, sessionID string) {
	sigwinchCh := make(chan os.Signal, 1)
	signal.Notify(sigwinchCh, syscall.SIGWINCH)
	defer signal.Stop(sigwinchCh)
	for {
		select {
		case <-ctx.Done():
			return
		case <-sigwinchCh:
			cols, rows, err := term.GetSize(int(os.Stdin.Fd()))
			if err == nil {
				_, _ = client.Resize(ctx, &pb.ResizeRequest{
					ProjectId: projectID,
					SessionId: sessionID,
					Rows:      int32(rows),
					Cols:      int32(cols),
				})
			}
		}
	}
}
