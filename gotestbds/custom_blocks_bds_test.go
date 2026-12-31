package gotestbds

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/nbt"
	"github.com/sandertv/gophertunnel/minecraft/protocol/login"
	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
)

// bdsDirEnv names an unpacked Bedrock Dedicated Server. The live test copies it,
// so the original directory is never written to.
const bdsDirEnv = "GOTESTBDS_BDS_DIR"

// bdsCaptureEnv optionally names a directory that receives what the server sent
// (block definitions and network IDs), the source of the captured unit fixture.
const bdsCaptureEnv = "GOTESTBDS_BDS_CAPTURE"

const customBlocksPack = "../testdata/custom-blocks-pack"

// blockCell is one block the server is told to place, and where.
type blockCell struct {
	Name      string         `json:"name"`
	States    map[string]any `json:"states"`
	NetworkID uint32         `json:"networkId"`
	pos       cube.Pos
}

// TestCustomBlocksAgainstBDS places every permutation of an original behavior
// pack on a real server and requires getBlock to report what the server
// confirms is there, with network IDs sent both as hashes and as palette
// indexes. Vanilla blocks are included because custom blocks shift the palette.
func TestCustomBlocksAgainstBDS(t *testing.T) {
	dir := os.Getenv(bdsDirEnv)
	if dir == "" {
		t.Skipf("set %s to an unpacked Bedrock Dedicated Server to run this test", bdsDirEnv)
	}
	for _, hashed := range []bool{true, false} {
		t.Run(fmt.Sprintf("hashes=%v", hashed), func(t *testing.T) {
			t.Parallel()
			testCustomBlocksAgainstBDS(t, dir, hashed)
		})
	}
}

func testCustomBlocksAgainstBDS(t *testing.T, dir string, hashed bool) {
	srv := startBDS(t, dir, hashed)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()

	fleet, leave := joinBDS(t, ctx, srv, "BlockBot")
	var state struct {
		Position struct{ X, Z float64 } `json:"position"`
	}
	runData(t, ctx, fleet, "BlockBot", "getState", nil, &state)

	cells := blockCells()
	for i := range cells {
		// Above the flat world's surface at -60. The gaps keep neighbours from
		// changing each other's states.
		cells[i].pos = cube.Pos{
			int(state.Position.X) + 2*(i%8) - 8,
			-50 + 2*(i/64),
			int(state.Position.Z) + 2*(i/8%8) - 8,
		}
	}
	// Corners and connections only leave their defaults next to a neighbour.
	joined := joinedCells(cube.Pos{int(state.Position.X) - 8, -40, int(state.Position.Z)})
	cells = append(cells, joined...)

	for _, c := range cells {
		srv.command(t, fmt.Sprintf("setblock %d %d %d %s", c.pos[0], c.pos[1], c.pos[2], blockSpec(c)))
	}
	for i := range cells {
		c := &cells[i]
		candidates := []map[string]any{c.States}
		if i >= len(cells)-len(joined) {
			candidates = permutations(jointStates[c.Name])
		}
		c.States = nil
		for _, states := range candidates {
			c.States = states
			if srv.confirms(t, *c) {
				break
			}
			c.States = nil
		}
		if c.States == nil {
			t.Fatalf("server confirms none of %v for %s\n%s", candidates, c.Name, srv.tail(6))
		}
	}

	t.Run("block updates", func(t *testing.T) { checkCells(t, ctx, fleet, "BlockBot", cells) })
	writeCapture(t, fleet, "BlockBot", srv.version(), hashed, cells)
	leave()

	// A bot joining later receives the same blocks as sub-chunk palettes.
	fleet, leave = joinBDS(t, ctx, srv, "LateBot")
	defer leave()
	t.Run("chunks", func(t *testing.T) { checkCells(t, ctx, fleet, "LateBot", cells) })
}

// checkCells waits for the bot to report every cell as the server confirmed it.
func checkCells(t *testing.T, ctx context.Context, fleet *Fleet, name string, cells []blockCell) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for _, c := range cells {
		want := map[string]any{"name": c.Name, "properties": jsonValue(t, c.States)}
		params, _ := json.Marshal(map[string]any{"pos": map[string]int{"x": c.pos[0], "y": c.pos[1], "z": c.pos[2]}})
		var got map[string]any
		for {
			got = nil
			runData(t, ctx, fleet, name, "getBlock", params, &got)
			if reflect.DeepEqual(got, want) || time.Now().After(deadline) {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("bot sees %v, server confirmed %v", got, want)
		}
	}
}

// blockCells lists every permutation of the pack in testdata, plus vanilla
// blocks spread over the palette.
func blockCells() []blockCell {
	const ns = "gtb_fixture:"
	bools := []any{false, true}
	cardinal := []any{"south", "west", "north", "east"}
	faces := []any{"down", "up", "south", "north", "west", "east"}
	half := []any{"bottom", "top"}
	ints := func(n int) (out []any) {
		for i := range n {
			out = append(out, i)
		}
		return out
	}
	var cells []blockCell
	add := func(name string, states map[string][]any) {
		for _, combo := range permutations(states) {
			cells = append(cells, blockCell{Name: name, States: combo})
		}
	}
	add(ns+"plain", nil)
	add(ns+"explicit", map[string][]any{ns + "open": bools, ns + "level": ints(4), ns + "kind": {"red", "green", "blue"}})
	add(ns+"cardinal", map[string][]any{"minecraft:cardinal_direction": cardinal})
	add(ns+"facing", map[string][]any{"minecraft:facing_direction": faces})
	add(ns+"rotation", map[string][]any{"minecraft:sixteen_way_rotation": ints(16)})
	add(ns+"placement", map[string][]any{"minecraft:block_face": faces, "minecraft:vertical_half": half})
	// Blocks that combine traits have too many permutations to place them all.
	// Moving one state at a time off its default still shows its weight in the
	// palette, and the last cell moves every state at once.
	sample := func(name string, states map[string][]any) {
		first, last := map[string]any{}, map[string]any{}
		for key, values := range states {
			first[key], last[key] = values[0], values[len(values)-1]
		}
		cells = append(cells, blockCell{Name: name, States: first}, blockCell{Name: name, States: last})
		for _, key := range slices.Sorted(maps.Keys(states)) {
			moved := maps.Clone(first)
			moved[key] = states[key][1]
			cells = append(cells, blockCell{Name: name, States: moved})
		}
	}
	sample(ns+"directions", map[string][]any{
		"minecraft:block_face": faces, "minecraft:vertical_half": half,
		"minecraft:cardinal_direction": cardinal, "minecraft:facing_direction": faces,
		"minecraft:sixteen_way_rotation": ints(16),
	})
	sample(ns+"shared", map[string][]any{
		ns + "kind": {"red", "green", "blue"}, ns + "level": ints(6), ns + "alpha": ints(2), ns + "open": bools,
	})
	add(ns+"corner", map[string][]any{"minecraft:cardinal_direction": cardinal, "minecraft:corner": {"none"}})
	add(ns+"connection", map[string][]any{
		"minecraft:connection_north": {false}, "minecraft:connection_south": {false},
		"minecraft:connection_west": {false}, "minecraft:connection_east": {false},
	})
	add(ns+"mixed", map[string][]any{
		ns + "lit": bools, "minecraft:cardinal_direction": cardinal, "minecraft:vertical_half": half,
	})
	for _, name := range []string{"stone", "gold_block", "diamond_block", "glass", "obsidian", "bookshelf", "snow_bricks"} {
		add("minecraft:"+name, nil)
	}
	add("minecraft:bedrock", map[string][]any{"infiniburn_bit": bools})
	add("minecraft:hay_block", map[string][]any{"pillar_axis": {"x", "y", "z"}, "deprecated": {0}})
	return cells
}

// jointStates are the blocks whose states the server derives from neighbours.
var jointStates = map[string]map[string][]any{
	"gtb_fixture:corner": {
		"minecraft:cardinal_direction": {"south", "west", "north", "east"},
		"minecraft:corner":             {"none", "inner_left", "inner_right", "outer_left", "outer_right"},
	},
	"gtb_fixture:multi": {"minecraft:multi_block_part": {0, 1, 2}},
	"gtb_fixture:multi_turned": {
		"minecraft:multi_block_part": {0, 1}, "minecraft:cardinal_direction": {"south", "west", "north", "east"},
	},
	"gtb_fixture:joints": {
		"minecraft:cardinal_direction": {"south", "west"}, "minecraft:corner": {"none"}, "minecraft:vertical_half": {"bottom", "top"},
		"minecraft:connection_north": {false, true}, "minecraft:connection_south": {false, true},
		"minecraft:connection_west": {false, true}, "minecraft:connection_east": {false, true},
	},
	"gtb_fixture:links": {
		"minecraft:facing_direction": {"down", "up"}, "minecraft:sixteen_way_rotation": {0, 1}, "minecraft:block_face": {"down", "up"},
		"minecraft:connection_north": {false, true}, "minecraft:connection_south": {false, true},
		"minecraft:connection_west": {false, true}, "minecraft:connection_east": {false, true},
	},
	"gtb_fixture:connection": {
		"minecraft:connection_north": {false, true}, "minecraft:connection_south": {false, true},
		"minecraft:connection_west": {false, true}, "minecraft:connection_east": {false, true},
	},
}

// joinedCells lays out a cross of connecting blocks and four stair-like
// corners. The states written here are only what is asked for: the server
// decides the final ones.
func joinedCells(at cube.Pos) []blockCell {
	const corner, connection = "gtb_fixture:corner", "gtb_fixture:connection"
	var cells []blockCell
	for _, d := range []cube.Pos{{0, 0, 0}, {1, 0, 0}, {-1, 0, 0}, {0, 0, 1}, {0, 0, -1}} {
		cells = append(cells, blockCell{Name: connection, States: map[string]any{}, pos: at.Add(d)})
	}
	for i := range 3 {
		cells = append(cells, blockCell{Name: "gtb_fixture:multi", States: map[string]any{"minecraft:multi_block_part": i}, pos: at.Add(cube.Pos{0, i, 6})})
	}
	for i := range 2 {
		cells = append(cells, blockCell{Name: "gtb_fixture:multi_turned", States: map[string]any{
			"minecraft:multi_block_part": i, "minecraft:cardinal_direction": "west",
		}, pos: at.Add(cube.Pos{3, i, 6})})
	}
	for i, states := range []map[string]any{
		{}, {"minecraft:cardinal_direction": "west"}, {"minecraft:vertical_half": "top"},
	} {
		p := at.Add(cube.Pos{5 * i, 4, 0})
		cells = append(cells,
			blockCell{Name: "gtb_fixture:joints", States: states, pos: p},
			blockCell{Name: "gtb_fixture:joints", States: states, pos: p.Add(cube.Pos{1, 0, 0})})
	}
	for i, states := range []map[string]any{
		{}, {"minecraft:facing_direction": "up"}, {"minecraft:sixteen_way_rotation": 1}, {"minecraft:block_face": "up"},
	} {
		p := at.Add(cube.Pos{4 * i, 4, 5})
		cells = append(cells,
			blockCell{Name: "gtb_fixture:links", States: states, pos: p},
			blockCell{Name: "gtb_fixture:links", States: states, pos: p.Add(cube.Pos{0, 0, 1})})
	}
	for i := range 4 {
		p := at.Add(cube.Pos{4 + 4*i, 0, 0})
		side, turned := 1, "west"
		if i&1 != 0 {
			side = -1
		}
		if i&2 != 0 {
			turned = "east"
		}
		cells = append(cells,
			blockCell{Name: corner, States: map[string]any{"minecraft:cardinal_direction": turned}, pos: p.Add(cube.Pos{0, 0, side})},
			blockCell{Name: corner, States: map[string]any{"minecraft:cardinal_direction": "south"}, pos: p})
	}
	return cells
}

// permutations lists every combination of the states passed.
func permutations(states map[string][]any) []map[string]any {
	combos := []map[string]any{{}}
	for _, key := range slices.Sorted(maps.Keys(states)) {
		var next []map[string]any
		for _, combo := range combos {
			for _, value := range states[key] {
				c := maps.Clone(combo)
				c[key] = value
				next = append(next, c)
			}
		}
		combos = next
	}
	return combos
}

// blockSpec writes a cell the way Bedrock commands expect it.
func blockSpec(c blockCell) string {
	var states []string
	for _, key := range slices.Sorted(maps.Keys(c.States)) {
		value, _ := json.Marshal(c.States[key])
		states = append(states, fmt.Sprintf("%q=%s", key, value))
	}
	return fmt.Sprintf("%s [%s]", c.Name, strings.Join(states, ","))
}

func jsonValue(t *testing.T, v any) (out any) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// runData runs one instruction as the control API does and decodes its data.
func runData(t *testing.T, ctx context.Context, fleet *Fleet, name, action string, params json.RawMessage, out any) {
	t.Helper()
	if params == nil {
		params = json.RawMessage("{}")
	}
	res := fleet.Run(ctx, name, "", action, params, 5000)
	var envelope struct {
		Status string          `json:"status"`
		Data   json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(res.Body, &envelope); err != nil || res.Code != 200 || envelope.Status != StatusSuccess {
		t.Fatalf("%s: code %d, body %s, err %v", action, res.Code, res.Body, err)
	}
	if err := json.Unmarshal(envelope.Data, out); err != nil {
		t.Fatalf("%s data %s: %v", action, envelope.Data, err)
	}
}

// joinBDS connects a bot and waits until its chunks have arrived.
func joinBDS(t *testing.T, ctx context.Context, srv *bds, name string) (*Fleet, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	fleet := NewFleet()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	test := &Test{
		Dialer: minecraft.Dialer{
			IdentityData:       login.IdentityData{DisplayName: name, Identity: uuid.NewSHA1(uuid.Nil, []byte(name)).String()},
			ErrorLog:           logger,
			MaxDecompressedLen: 256 << 20,
		},
		RemoteAddress: fmt.Sprintf("http://127.0.0.1:%d", srv.port),
		Logger:        logger,
		Fleet:         fleet,
	}
	done := make(chan error, 1)
	go func() { done <- test.RunCtx(ctx) }()
	stop := sync.OnceFunc(func() {
		cancel()
		<-done
	})
	t.Cleanup(stop)

	deadline := time.Now().Add(90 * time.Second)
	for {
		var state struct {
			Chunks struct{ Loaded, Expected int } `json:"chunks"`
		}
		if online := fleet.List(); len(online) == 1 {
			runData(t, ctx, fleet, name, "getState", json.RawMessage(`{"chunkRadius":2}`), &state)
		}
		if state.Chunks.Expected > 0 && state.Chunks.Loaded == state.Chunks.Expected {
			return fleet, stop
		}
		select {
		case err := <-done:
			done <- err
			t.Fatalf("%s left before its chunks arrived: %v\n%s", name, err, srv.tail(40))
		case <-time.After(200 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s loaded %+v\n%s", name, state.Chunks, srv.tail(40))
		}
	}
}

// writeCapture records the server's own description of the pack.
func writeCapture(t *testing.T, fleet *Fleet, name, version string, hashed bool, cells []blockCell) {
	t.Helper()
	dir := os.Getenv(bdsCaptureEnv)
	if dir == "" {
		return
	}
	type definition struct {
		Name string `json:"name"`
		NBT  string `json:"nbt,omitempty"`
	}
	capture := struct {
		Version string       `json:"version"`
		Hashed  bool         `json:"hashed"`
		Blocks  []definition `json:"blocks"`
		Cells   []blockCell  `json:"cells"`
	}{Version: version, Hashed: hashed, Cells: slices.Clone(cells)}
	fleet.mu.Lock()
	b := fleet.bots[name].bot
	fleet.mu.Unlock()
	<-b.Execute(func(a *actor.Actor) {
		for i := range capture.Cells {
			capture.Cells[i].NetworkID, _ = a.World().NetworkBlockRuntimeID(capture.Cells[i].pos, 0)
		}
	})
	for _, entry := range b.Conn().GameData().CustomBlocks {
		// The server also lists data-driven vanilla blocks. Their names are
		// enough: the definitions are Mojang's.
		if strings.HasPrefix(entry.Name, "minecraft:") {
			capture.Blocks = append(capture.Blocks, definition{Name: entry.Name})
			continue
		}
		data, err := nbt.MarshalEncoding(entry.Properties, nbt.LittleEndian)
		if err != nil {
			t.Fatal(err)
		}
		capture.Blocks = append(capture.Blocks, definition{entry.Name, base64.StdEncoding.EncodeToString(data)})
	}
	data, err := json.MarshalIndent(capture, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("hashes-%v.json", hashed)), append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

// bds is a running server on its own copy of the files, world and port.
type bds struct {
	port  int
	stdin io.Writer

	mu    sync.Mutex
	lines []string
}

func startBDS(t *testing.T, src string, hashed bool) *bds {
	t.Helper()
	dir := t.TempDir()
	for _, entry := range mustReadDir(t, src) {
		if entry.Name() == "worlds" {
			continue
		}
		copyInto(t, filepath.Join(src, entry.Name()), filepath.Join(dir, entry.Name()))
	}
	world := filepath.Join(dir, "worlds", "blocks")
	if err := os.MkdirAll(world, 0o755); err != nil {
		t.Fatal(err)
	}
	copyInto(t, filepath.Join(customBlocksPack, "world_behavior_packs.json"), filepath.Join(world, "world_behavior_packs.json"))
	copyInto(t, customBlocksPack, filepath.Join(world, "behavior_packs", "custom_blocks"))

	srv := &bds{port: freePort(t)}
	writeProperties(t, filepath.Join(dir, "server.properties"), map[string]string{
		"online-mode": "false", "allow-list": "false", "level-name": "blocks",
		"server-port": fmt.Sprint(srv.port), "server-portv6": fmt.Sprint(freePort(t)),
		"enable-lan-visibility": "false", "level-type": "FLAT", "gamemode": "creative",
		"difficulty": "peaceful", "view-distance": "5", "content-log-console-output-enabled": "true",
		"content-log-file-enabled":     "true",
		"block-network-ids-are-hashes": fmt.Sprint(hashed),
	})

	exe := "./bedrock_server"
	if _, err := os.Stat(filepath.Join(dir, "bedrock_server.exe")); err == nil {
		exe += ".exe"
	}
	cmd := exec.Command(filepath.Join(dir, exe))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH=.")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	srv.stdin = stdin
	read := make(chan struct{})
	go func() {
		defer close(read)
		for sc := bufio.NewScanner(stdout); sc.Scan(); {
			srv.mu.Lock()
			srv.lines = append(srv.lines, sc.Text())
			srv.mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		_, _ = io.WriteString(stdin, "stop\n")
		timer := time.AfterFunc(30*time.Second, func() { _ = cmd.Process.Kill() })
		<-read
		_ = cmd.Wait()
		timer.Stop()
	})
	if srv.waitFor(`Server started`, 0, 2*time.Minute) == "" {
		t.Fatalf("server did not start\n%s", srv.tail(80))
	}
	if line := srv.waitFor(`\[Blocks\]`, 0, 0); line != "" {
		t.Fatalf("the pack did not load cleanly: %s", line)
	}
	// Signaling starts listening slightly later than that line is printed.
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", srv.port))
		if err == nil {
			_ = conn.Close()
			return srv
		}
		if time.Now().After(deadline) {
			t.Fatalf("server is not listening: %v\n%s", err, srv.tail(80))
		}
	}
}

// confirms asks the server whether exactly this block is at the cell.
func (s *bds) confirms(t *testing.T, c blockCell) bool {
	t.Helper()
	s.mu.Lock()
	from := len(s.lines)
	s.mu.Unlock()
	s.command(t, fmt.Sprintf("testforblock %d %d %d %s", c.pos[0], c.pos[1], c.pos[2], blockSpec(c)))
	at := fmt.Sprintf(`block at %d, ?%d, ?%d\b`, c.pos[0], c.pos[1], c.pos[2])
	return strings.Contains(s.waitFor(at, from, 20*time.Second), "Successfully found")
}

func (s *bds) command(t *testing.T, line string) {
	t.Helper()
	if _, err := io.WriteString(s.stdin, line+"\n"); err != nil {
		t.Fatal(err)
	}
}

// waitFor returns the first line matching pattern, skipping the first from
// lines of output, or "" on timeout.
func (s *bds) waitFor(pattern string, from int, timeout time.Duration) string {
	re := regexp.MustCompile(pattern)
	for deadline := time.Now().Add(timeout); ; time.Sleep(10 * time.Millisecond) {
		s.mu.Lock()
		i := slices.IndexFunc(s.lines[from:], re.MatchString)
		line := ""
		if i >= 0 {
			line = s.lines[from+i]
		}
		s.mu.Unlock()
		if line != "" || time.Now().After(deadline) {
			return line
		}
	}
}

func (s *bds) tail(n int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.lines[max(0, len(s.lines)-n):], "\n")
}

func (s *bds) version() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, line := range s.lines {
		if _, version, ok := strings.Cut(line, "Version: "); ok {
			return version
		}
	}
	return ""
}

func mustReadDir(t *testing.T, dir string) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

// copyInto copies a file or a directory tree, keeping execute permissions.
func copyInto(t *testing.T, src, dst string) {
	t.Helper()
	info, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	if info.IsDir() {
		if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
			t.Fatal(err)
		}
		return
	}
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, info.Mode().Perm()); err != nil {
		t.Fatal(err)
	}
}

func writeProperties(t *testing.T, path string, set map[string]string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		key, _, _ := strings.Cut(line, "=")
		if _, replaced := set[key]; !replaced {
			out = append(out, line)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(set)) {
		out = append(out, key+"="+set[key])
	}
	if err := os.WriteFile(path, []byte(strings.Join(out, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	conn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	return conn.Addr().(*net.TCPAddr).Port
}
