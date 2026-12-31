package env_test

import (
	"image"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/smell-of-curry/go-test-bds/gotestbds/env"
	"github.com/smell-of-curry/go-test-bds/gotestbds/mcpserver"
)

func TestMCPScreenshot(t *testing.T) {
	m, bdsDir := env.NewTestManager(t)
	viewer := env.NewTestViewer(t, m)
	client, server := mcp.NewInMemoryTransports()
	go func() {
		_ = mcpserver.New(m, mcpserver.Options{BDSDir: bdsDir, ViewerDir: viewer}).Run(t.Context(), server)
	}()
	a := connect(t, client)
	a.must("start_environment", object{"name": "seen", "viewer": true})
	if got := a.must("screenshot", object{"environment": "seen", "label": "x"}); !strings.Contains(got, `"label":"x"`) {
		t.Errorf("screenshot: %s", got)
	}
	a.must("stop_environment", object{"environment": "seen"})
}

// TestLiveViewers gives two environments a viewer at the same time and proves by
// the colours in the pictures that each shows its own world, also after a run
// has ended and after the bot has left and come back. It needs
// GOTESTBDS_LIVE_BINARY and a built viewer in GOTESTBDS_VIEWER_DIR.
// GOTESTBDS_LIVE_LOGS keeps the pictures and logs.
func TestLiveViewers(t *testing.T) {
	binary := os.Getenv("GOTESTBDS_LIVE_BINARY")
	if binary == "" || os.Getenv("GOTESTBDS_VIEWER_DIR") == "" {
		t.Skip("set GOTESTBDS_LIVE_BINARY and GOTESTBDS_VIEWER_DIR to run against a real BDS")
	}
	root := t.TempDir()
	cmd := exec.Command(binary, "mcp", "--root", root)
	cmd.Stderr = os.Stderr
	a := connect(t, &mcp.CommandTransport{Command: cmd})
	m, err := env.NewManager(root)
	if err != nil {
		t.Fatal(err)
	}

	// red and lime are the dominant channel of a concrete block's colour.
	const red, lime = 0, 1
	agents := []struct {
		name  string
		color int
	}{{"red", red}, {"lime", lime}}
	block := []string{"red_concrete", "lime_concrete"}

	t.Cleanup(func() {
		infos, err := m.List()
		if err != nil {
			t.Error(err)
		}
		for _, info := range infos {
			if t.Failed() {
				raw, _ := os.ReadFile(info.Logs.Viewer)
				t.Logf("%s: viewer log:\n%s", info.Name, raw)
				raw, _ = os.ReadFile(info.Logs.Bot)
				t.Logf("%s: bot log:\n%s", info.Name, raw)
			}
			a.must("stop_environment", object{"environment": info.Name})
		}
	})
	var wg sync.WaitGroup
	for _, agent := range agents {
		wg.Go(func() {
			if text, failed := a.call("start_environment", object{"name": agent.name, "viewer": true}); failed {
				t.Errorf("%s: %s", agent.name, text)
			}
		})
	}
	wg.Wait()
	if t.Failed() {
		return
	}

	run := func(name, command string) string {
		t.Helper()
		return a.must("run_command", object{"environment": name, "command": command})
	}
	eventually := func(what string, check func() bool) {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); !check(); time.Sleep(200 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("waited too long for %s", what)
			}
		}
	}
	// stage puts the bot on a platform in the sky, in front of a wall, both of
	// one colour.
	stage := func(name string, color int) {
		t.Helper()
		run(name, "time set noon")
		run(name, "tp TestBot 0.5 200 0.5")
		eventually(name+": the platform", func() bool {
			return strings.Contains(run(name, "fill -6 199 -6 6 199 6 "+block[color]), "blocks filled")
		})
		run(name, "fill -6 200 6 6 206 6 "+block[color])
		run(name, "tp TestBot 0.5 200 0.5")
		eventually(name+": the bot to see it", func() bool {
			seen, _ := a.call("look_at_block", object{"environment": name, "pos": object{"x": 0, "y": 201, "z": 6}})
			return strings.Contains(seen, block[color])
		})
	}
	picture := func(name, label string, color int) {
		t.Helper()
		shot := decode[struct{ File string }](t, a.must("screenshot", object{"environment": name, "label": label}))
		share, grid := colors(t, shot.File)
		t.Logf("%s, %s: red %.0f%%, lime %.0f%%\n%s", name, label, share[red]*100, share[lime]*100, grid)
		if share[color] < 0.1 || share[1-color] > 0.01 {
			t.Errorf("%s, %s: the picture does not show %s", name, label, block[color])
		}
		if target := os.Getenv("GOTESTBDS_LIVE_LOGS"); target != "" {
			raw, err := os.ReadFile(shot.File)
			if err == nil {
				err = os.MkdirAll(target, 0o755)
			}
			if err == nil {
				err = os.WriteFile(filepath.Join(target, name+"-"+label+".png"), raw, 0o644)
			}
			if err != nil {
				t.Log(err)
			}
		}
	}

	for _, agent := range agents {
		stage(agent.name, agent.color)
	}
	for _, agent := range agents {
		picture(agent.name, "first", agent.color)
	}

	// The end of a run used to end the program that takes the pictures.
	for _, phase := range []string{"runStart", "runEnd"} {
		a.must("bot_action", object{"environment": "red", "action": "viewerMark", "parameters": object{"phase": phase, "runId": "one"}})
	}
	picture("red", "after-a-run", red)

	// A bot that comes back is watched again, and what is shown is new.
	joined := func() int {
		infos, err := m.List()
		if err != nil {
			t.Fatal(err)
		}
		for _, info := range infos {
			if info.Name == "red" {
				raw, err := os.ReadFile(info.Logs.BDS)
				if err != nil {
					t.Fatal(err)
				}
				return strings.Count(string(raw), "Player Spawned: TestBot")
			}
		}
		return 0
	}
	before := joined()
	a.must("bot_action", object{"environment": "red", "action": "rejoin"})
	eventually("the bot to come back", func() bool {
		_, failed := a.call("get_state", object{"environment": "red"})
		return joined() > before && !failed
	})
	stage("red", lime)
	picture("red", "after-a-rejoin", lime)

	// Drawing must not take the processor away from the bot: one that ticks too
	// slowly fails tests that have nothing to do with pictures.
	infos, err := m.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, info := range infos {
		raw, err := os.ReadFile(info.Logs.Bot)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %d slow windows, %d stalls", info.Name,
			strings.Count(string(raw), "ticking below the client rate"), strings.Count(string(raw), "tick loop has stalled"))
	}

	for _, agent := range agents {
		a.must("stop_environment", object{"environment": agent.name})
	}
}

// colors returns the share of clearly red and clearly lime pixels, and a coarse
// map of the picture for the log.
func colors(t *testing.T, path string) (share [2]float64, grid string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	size := img.Bounds()
	at := func(x, y int) byte {
		r, g, b, _ := img.At(x, y).RGBA()
		switch {
		case r > 2*g && r > 2*b && r > 0x3000:
			return 'R'
		case g > r*5/4 && g > 2*b && g > 0x3000:
			return 'L'
		}
		return '.'
	}
	for y := size.Min.Y; y < size.Max.Y; y++ {
		for x := size.Min.X; x < size.Max.X; x++ {
			switch at(x, y) {
			case 'R':
				share[0]++
			case 'L':
				share[1]++
			}
		}
	}
	for i := range share {
		share[i] /= float64(size.Dx() * size.Dy())
	}
	const columns, rows = 64, 18
	var out strings.Builder
	for y := range rows {
		for x := range columns {
			out.WriteByte(at(size.Min.X+(2*x+1)*size.Dx()/(2*columns), size.Min.Y+(2*y+1)*size.Dy()/(2*rows)))
		}
		out.WriteByte('\n')
	}
	return share, out.String()
}
