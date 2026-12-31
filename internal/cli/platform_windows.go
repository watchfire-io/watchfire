//go:build windows

package cli

import (
	"context"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/term"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/watchfire-io/watchfire/internal/daemonclient"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

// askDaemonToStop tells the daemon to shut down and does not wait for it.
// Windows has no SIGTERM, so it is asked over its API.
func askDaemonToStop(info *models.DaemonInfo) error {
	conn, err := daemonclient.Dial(info)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = pb.NewDaemonServiceClient(conn).Shutdown(ctx, &emptypb.Empty{})
	return err
}

// inBackground gives cmd a hidden console of its own: it survives this one,
// does not get its Ctrl+C, and the programs it starts open no windows.
func inBackground(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP}
}

// terminalSize asks the output: Windows knows no size for the input.
func terminalSize() (cols, rows int, err error) { return term.GetSize(int(os.Stdout.Fd())) }

// showEscapes makes the console act on escape sequences instead of printing
// them. Windows Terminal always does; the older console has to be told.
func showEscapes() {
	h := windows.Handle(os.Stdout.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) == nil {
		_ = windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
	}
}
