package config

import (
	"os"
	"os/exec"
	"testing"
)

func TestProcessAlive(t *testing.T) {
	if !processAlive(os.Getpid()) {
		t.Error("this process is not seen as running")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if processAlive(cmd.Process.Pid) {
		t.Error("a process that ended is seen as running")
	}
}

func TestDaemonLockIsExclusive(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := EnsureGlobalDir(); err != nil {
		t.Fatal(err)
	}
	f, err := AcquireDaemonLock()
	if err != nil {
		t.Fatal(err)
	}
	if second, lockErr := AcquireDaemonLock(); lockErr == nil {
		_ = second.Close()
		t.Error("two holders of the daemon lock")
	}
	_ = f.Close()
	again, err := AcquireDaemonLock()
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	_ = again.Close()
}
