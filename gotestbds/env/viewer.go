package env

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/smell-of-curry/go-test-bds/gotestbds/assets"
)

// viewerDirEnv names the built viewer for every `up`.
const viewerDirEnv = "GOTESTBDS_VIEWER_DIR"

// The parts of a built viewer: the web app that draws the world, the program
// that opens it in a browser, and the release of the vanilla textures it needs.
var (
	viewerApp      = "dist"
	viewerCapture  = filepath.Join("dist-capture", "cli.cjs")
	viewerBaseline = "baseline.tag"
)

// viewerSetup is what `up` found out about the viewer, for the supervisor.
type viewerSetup struct {
	// Dir is the built viewer folder, and Node the program that runs it.
	Dir  string `json:"dir"`
	Node string `json:"node"`
	// Baseline is the tag of the vanilla textures.
	Baseline string `json:"baseline"`
	// Cache is where those textures are, shared by all environments.
	Cache string `json:"cache"`
}

// DefaultViewerDir returns $GOTESTBDS_VIEWER_DIR, or the viewer folder of the
// checkout this program was built in: bin/gotestbds belongs to viewer.
func DefaultViewerDir() (string, error) {
	if dir := os.Getenv(viewerDirEnv); dir != "" {
		return dir, nil
	}
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(filepath.Dir(self)), "viewer"), nil
}

// findViewer checks everything the viewer needs that can be missing, before the
// environment takes a name or downloads anything.
func findViewer(dir string) (*viewerSetup, error) {
	if dir == "" {
		var err error
		if dir, err = DefaultViewerDir(); err != nil {
			return nil, err
		}
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	tag, err := assets.ReadPinFile(filepath.Join(dir, viewerBaseline))
	if err != nil {
		return nil, fmt.Errorf("no viewer folder at %s: name it with --viewer-dir or %s: %w", dir, viewerDirEnv, err)
	}
	for _, part := range []string{filepath.Join(viewerApp, "index.html"), viewerCapture} {
		if _, err := os.Stat(filepath.Join(dir, part)); err != nil {
			return nil, fmt.Errorf("the viewer is not built: run npm ci, npx playwright install chromium, npm run build and npm run build:capture in %s: %w", dir, err)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		return nil, fmt.Errorf("the viewer needs Node.js: %w", err)
	}
	return &viewerSetup{Dir: dir, Node: node, Baseline: tag}, nil
}

// ensureTextures downloads the vanilla textures on first use. Concurrent
// callers share one download, and the bots only ever find a complete one.
func (m *Manager) ensureTextures(ctx context.Context, v *viewerSetup) error {
	v.Cache = filepath.Join(m.Root, "viewer")
	return withLock(ctx, filepath.Join(v.Cache, v.Baseline+".lock"), func() error {
		if _, err := assets.EnsureBaseline(ctx, v.Cache, v.Baseline, nil, false); err != nil {
			return fmt.Errorf("the viewer needs the vanilla textures: %w", err)
		}
		return nil
	})
}

func viewerBase(ports Ports) string {
	return "http://127.0.0.1:" + strconv.Itoa(ports.Viewer)
}

// viewerArgs has the bot serve its view. Packs are unpacked per environment: the
// cache goes by a pack's id and version, and an add-on under test changes
// without a new version.
func viewerArgs(s *state) []string {
	return []string{
		"--viewer-address", "127.0.0.1:" + strconv.Itoa(s.Info.Ports.Viewer),
		"--viewer-app", filepath.Join(s.Viewer.Dir, viewerApp),
		"--viewer-artifacts", s.Info.Artifacts,
		"--viewer-cache", s.Viewer.Cache,
		"--viewer-pack-dir", filepath.Join(s.Info.Dir, "viewer-packs"),
		"--viewer-baseline", s.Viewer.Baseline,
		"--viewer",
	}
}

// viewerReady is what the capture program says once its page shows the world.
var viewerReady = regexp.MustCompile(`stills attached`)

// startViewer opens the bot's view in a headless browser that takes the
// screenshots. It returns nil when the environment has no viewer.
func (sv *supervisor) startViewer(ctx context.Context, bds *child) (*child, error) {
	setup, info := sv.state.Viewer, sv.state.Info
	if setup == nil {
		return nil, nil
	}
	file, err := os.Create(info.Logs.Viewer)
	if err != nil {
		return nil, err
	}
	watch := newLineWatch(file, viewerReady)
	cmd := exec.Command(setup.Node, filepath.Join(setup.Dir, viewerCapture),
		"--stream", viewerBase(info.Ports), "--bot", info.Bot, "--stills")
	cmd.Dir = filepath.Join(sv.dir, "bot")
	cmd.Env = botEnv()
	cmd.Stdout, cmd.Stderr = watch, watch
	viewer, err := startChild("the viewer", cmd)
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("start the viewer: %w", err)
	}
	go func() {
		<-viewer.done
		watch.flush()
		_ = file.Close()
	}()
	if err := sv.update(func(s *state) { s.Browser = viewer.id }); err != nil {
		return viewer, err
	}
	return viewer, watch.waitAlso(ctx, viewerReady, bds, viewer, "the viewer to show the world")
}
