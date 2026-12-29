package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestHasKeychainNeedsOneInHome(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	if hasKeychain() {
		t.Error("a HOME without a keychain would raise a system dialog")
	}
	dir := filepath.Join(home, "Library", "Keychains")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "login.keychain-db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !hasKeychain() {
		t.Error("the login keychain was not found")
	}
}
