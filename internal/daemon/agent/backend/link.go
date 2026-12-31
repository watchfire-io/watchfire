package backend

import (
	"io"
	"os"
	"os/exec"
	"runtime"
)

// linkInto makes link stand for target, a file or folder of the user's agent
// configuration. Windows lets only administrators and developers create
// symlinks, so there a hard link or a junction takes its place, or a copy.
func linkInto(target, link string) error {
	err := os.Symlink(target, link)
	if err == nil || runtime.GOOS != "windows" {
		return err
	}
	info, statErr := os.Stat(target)
	if statErr != nil {
		return err
	}
	if info.IsDir() {
		return exec.Command("cmd", "/C", "mklink", "/J", link, target).Run() //nolint:gosec // paths under the user's home
	}
	if os.Link(target, link) == nil {
		return nil
	}
	return copyFile(target, link)
}

func copyFile(from, to string) error {
	in, err := os.Open(from) //nolint:gosec // the user's own agent configuration
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) //nolint:gosec // the session's own folder
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
