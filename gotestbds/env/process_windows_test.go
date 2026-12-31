package env

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// TestDownWaitsForHeldFiles takes an environment down while something else, such
// as a virus scanner, keeps one of its files for a while.
func TestDownWaitsForHeldFiles(t *testing.T) {
	s := newSandbox(t)
	dir := s.envDir("held")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeState(dir, &state{Info: Info{Name: "held", Dir: dir, Status: StatusStopped}}); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(filepath.Join(dir, "server.exe"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, windows.FILE_SHARE_READ, nil, windows.CREATE_ALWAYS, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(2*time.Second, func() { _ = windows.CloseHandle(h) })
	if err := s.Down(t.Context(), "held", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("folder is still there: %v", err)
	}
}
