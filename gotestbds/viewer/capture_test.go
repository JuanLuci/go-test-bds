package viewer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestCaptureNoSubscriberFailsFast pins the invariant that asking for a frame
// with nobody rendering errors immediately rather than waiting on a deadline.
func TestCaptureNoSubscriberFailsFast(t *testing.T) {
	hub, err := New(Options{Address: "127.0.0.1:0", ArtifactDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	hub.Register("TestBot")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	start := time.Now()
	_, err = hub.Capture(ctx, "TestBot", "label", 0, false)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, ErrNoSubscriber) {
		t.Fatalf("error=%v", err)
	}
	if elapsed > 200*time.Millisecond {
		t.Fatalf("Capture took %v; must fail immediately, not wait on ctx", elapsed)
	}
}

// The reported path is relative to a folder that a caller of the control API
// does not know, so the file has to be reported too.
func TestArtifactNamesItsFile(t *testing.T) {
	t.Chdir(t.TempDir())
	arts, err := newArtifactStore("shots")
	if err != nil {
		t.Fatal(err)
	}
	art, err := arts.writeArtifact(Artifact{Label: "a chest", Ext: "png"}, []byte("png"))
	if err != nil {
		t.Fatal(err)
	}
	if art.Path != "a-chest.png" || !filepath.IsAbs(art.File) {
		t.Errorf("got %+v", art)
	}
	if raw, err := os.ReadFile(art.File); err != nil || string(raw) != "png" {
		t.Errorf("%s: %q, %v", art.File, raw, err)
	}
}
