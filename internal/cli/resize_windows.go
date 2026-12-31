//go:build windows

package cli

import (
	"context"
	"time"

	pb "github.com/watchfire-io/watchfire/proto"
)

// watchWindowResize sends resize requests when the window's size changes.
func watchWindowResize(ctx context.Context, client pb.AgentServiceClient, projectID string) {
	watchSessionResize(ctx, client, projectID, "")
}

// watchSessionResize is watchWindowResize for one session of a project. There
// is no signal for a new size on Windows, so it looks now and then.
func watchSessionResize(ctx context.Context, client pb.AgentServiceClient, projectID, sessionID string) {
	lastCols, lastRows, _ := terminalSize()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		cols, rows, err := terminalSize()
		if err != nil || (cols == lastCols && rows == lastRows) {
			continue
		}
		lastCols, lastRows = cols, rows
		_, _ = client.Resize(ctx, &pb.ResizeRequest{
			ProjectId: projectID,
			SessionId: sessionID,
			Rows:      int32(rows),
			Cols:      int32(cols),
		})
	}
}
