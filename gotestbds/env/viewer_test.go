package env

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// NewTestViewer returns a viewer folder that works with the fakes, and prepares
// what it needs: Node.js on the path and textures in the cache of m.
func NewTestViewer(t *testing.T, m *Manager) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	node := filepath.Join(t.TempDir(), "node")
	if runtime.GOOS == "windows" {
		node += ".exe"
	}
	if err := os.WriteFile(node, raw, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(node)+string(os.PathListSeparator)+os.Getenv("PATH"))

	const tag = "v1.2.3"
	textures := filepath.Join(m.Root, "viewer", "baseline", tag)
	writeTestFile(t, filepath.Join(textures, "version.json"), `{"latest":{"version":"1.2.3"}}`)
	writeTestFile(t, filepath.Join(textures, "resource_pack", "manifest.json"), "{}")

	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, viewerBaseline), tag+"\n")
	writeTestFile(t, filepath.Join(dir, viewerApp, "index.html"), "")
	writeTestFile(t, filepath.Join(dir, viewerCapture), "")
	return dir
}

func withViewer(dir string) func(*UpOptions) {
	return func(o *UpOptions) { o.Viewer, o.ViewerDir = true, dir }
}

func TestEachEnvironmentHasItsOwnViewer(t *testing.T) {
	s := newSandbox(t)
	dir := NewTestViewer(t, s.Manager)
	names := []string{"a", "b", "c"}
	infos := make([]Info, len(names))
	errs := make([]error, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() {
			infos[i], errs[i] = s.up(name, withViewer(dir), func(o *UpOptions) { o.Bot = "Bot-" + name })
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("%s: %v", names[i], err)
		}
	}
	requireSeparate(t, infos)

	ports := map[int]bool{}
	for i, info := range infos {
		for _, port := range []int{info.Ports.Server, info.Ports.ServerV6, info.Ports.Control, info.Ports.Viewer} {
			if port == 0 || ports[port] {
				t.Errorf("%s: port %d is missing or shared", info.Name, port)
			}
			ports[port] = true
		}
		if info.PIDs.Viewer == 0 || info.Artifacts != filepath.Join(info.Dir, "artifacts") {
			t.Errorf("%s: %+v", info.Name, info)
		}
		// The viewer says which bot it is looking at.
		if log := waitForText(t, info.Logs.Viewer, "stills attached", 0); !strings.Contains(log, "view of Bot-"+names[i]+"\n") {
			t.Errorf("%s: looks at another bot: %s", info.Name, log)
		}
	}

	if err := s.Down(t.Context(), "b", false); err != nil {
		t.Fatal(err)
	}
	requireGone(t, infos[1])
	if _, err := startTime(infos[1].PIDs.Viewer); err == nil || portServed(infos[1].Ports.Viewer) {
		t.Error("the viewer outlived its environment")
	}
	left, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, info := range left {
		if info.PIDs.Viewer == 0 || info.Error != "" {
			t.Errorf("%s lost its viewer: %+v", info.Name, info)
		}
	}
}

func TestEnvironmentWithoutViewer(t *testing.T) {
	s := newSandbox(t)
	info := s.mustUp(t, "plain")
	if info.Ports.Viewer != 0 || info.PIDs.Viewer != 0 || info.ViewerAddress != "" || info.Artifacts != "" {
		t.Errorf("a viewer nobody asked for: %+v", info)
	}
}

// The server and the bot are still there to look into, but whoever asks has to
// learn why there are no more pictures.
func TestLostViewerIsReported(t *testing.T) {
	s := newSandbox(t)
	info := s.mustUp(t, "lost", withViewer(NewTestViewer(t, s.Manager)))
	p, err := os.FindProcess(info.PIDs.Viewer)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Kill(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		infos, err := s.List()
		if err != nil {
			t.Fatal(err)
		}
		if got := infos[0]; strings.HasPrefix(got.Error, "the viewer exited") {
			if got.Status != StatusRunning || !got.BotRunning || got.PIDs.Viewer != 0 {
				t.Errorf("got %+v", got)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("not reported: %+v", infos[0])
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestViewerFailuresLeaveNothingBehind(t *testing.T) {
	s := newSandbox(t)
	good := NewTestViewer(t, s.Manager)
	unbuilt, broken := t.TempDir(), t.TempDir()
	writeTestFile(t, filepath.Join(unbuilt, viewerBaseline), "v1.2.3")
	if err := os.CopyFS(broken, os.DirFS(good)); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(broken, viewerCapture), "no Chromium found")
	for name, tc := range map[string]struct{ dir, want string }{
		"missing": {t.TempDir(), "--viewer-dir"},
		"unbuilt": {unbuilt, "npm run build:capture"},
		"broken":  {broken, "no Chromium found"},
	} {
		if _, err := s.up(name, withViewer(tc.dir)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want an error with %q, got %v", name, tc.want, err)
		}
	}
	t.Setenv("PATH", "")
	if _, err := s.up("no-node", withViewer(good)); err == nil || !strings.Contains(err.Error(), "Node.js") {
		t.Errorf("without Node.js: %v", err)
	}
	if entries, err := os.ReadDir(s.envsDir()); err != nil || len(entries) != 0 {
		t.Fatalf("failed environments left folders: %v, %v", entries, err)
	}
}
