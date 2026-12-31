package env

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type sandbox struct {
	*Manager
	bdsDir string
}

func newSandbox(t *testing.T) sandbox {
	t.Helper()
	if bdsBinary == "" {
		t.Skip("no Bedrock Dedicated Server for " + runtime.GOOS)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bds := t.TempDir()
	raw, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bds, bdsBinary), raw, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(bds, "server.properties"), "# comment\nserver-port=19132\nserver-portv6=19133\nenable-lan-visibility=true\n")
	m, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := sandbox{m, bds}
	t.Cleanup(func() {
		infos, err := m.List()
		if err != nil {
			t.Error(err)
		}
		for _, info := range infos {
			if err := m.Down(context.Background(), info.Name, false); err != nil {
				t.Error(err)
			}
		}
	})
	return s
}

func (s sandbox) up(name string, change ...func(*UpOptions)) (Info, error) {
	o := UpOptions{Name: name, BDSDir: s.bdsDir, Bot: "TestBot", Timeout: 30 * time.Second}
	for _, c := range change {
		c(&o)
	}
	return s.Up(context.Background(), o)
}

func (s sandbox) mustUp(t *testing.T, name string, change ...func(*UpOptions)) Info {
	t.Helper()
	info, err := s.up(name, change...)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func waitForText(t *testing.T, path, text string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		raw, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(raw), text) {
			return string(raw)
		}
		if time.Now().After(deadline) {
			t.Fatalf("%q never appeared in %s:\n%s", text, path, raw)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func processes(info Info) []int {
	return []int{info.PIDs.Supervisor, info.PIDs.BDS, info.PIDs.Bot}
}

func requireGone(t *testing.T, info Info) {
	t.Helper()
	for _, what := range leftovers(info) {
		t.Errorf("%s: %s", info.Name, what)
	}
}

// leftovers lists what is still there of an environment that was taken down.
func leftovers(info Info) []string {
	var left []string
	for _, pid := range processes(info) {
		if _, err := startTime(pid); err == nil {
			left = append(left, fmt.Sprintf("process %d is still running", pid))
		}
	}
	for _, port := range []int{info.Ports.Server, info.Ports.ServerV6, info.Ports.Control} {
		if portServed(port) {
			left = append(left, fmt.Sprintf("port %d is still served", port))
		}
	}
	if _, err := os.Stat(info.Dir); !os.IsNotExist(err) {
		left = append(left, fmt.Sprintf("folder %s is still there: %v", info.Dir, err))
	}
	return left
}

// portServed reports whether a program still uses port. Binding its TCP side
// would not tell: Linux holds the port of a closed BDS connection for a minute
// after the server has exited.
func portServed(port int) bool {
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	if conn, err := net.DialTimeout("tcp4", address, time.Second); err == nil {
		_ = conn.Close()
		return true
	}
	udp, err := net.ListenPacket("udp4", net.JoinHostPort("", strconv.Itoa(port)))
	if err != nil {
		return true
	}
	_ = udp.Close()
	return false
}

func requireSeparate(t *testing.T, infos []Info) {
	t.Helper()
	seen := map[any]string{}
	for _, info := range infos {
		values := []any{info.Dir, info.World, info.Logs.BDS, info.Logs.Bot}
		for _, port := range []int{info.Ports.Server, info.Ports.ServerV6, info.Ports.Control} {
			values = append(values, port)
		}
		for _, pid := range processes(info) {
			if pid == 0 {
				t.Errorf("%s: missing process in %+v", info.Name, info.PIDs)
			}
			values = append(values, [1]int{pid})
		}
		for _, v := range values {
			if other, ok := seen[v]; ok {
				t.Errorf("%s and %s share %v", other, info.Name, v)
			}
			seen[v] = info.Name
		}
	}
}

func TestFourEnvironmentsAtOnce(t *testing.T) {
	s := newSandbox(t)
	names := []string{"a", "b", "c", "d"}
	infos := make([]Info, len(names))
	errs := make([]error, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() { infos[i], errs[i] = s.up(name) })
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("%s: %v", names[i], err)
		}
	}
	requireSeparate(t, infos)

	for _, info := range infos {
		if info.Status != StatusRunning || !info.BotRunning {
			t.Errorf("%s is not running: %+v", info.Name, info)
		}
		res, err := http.Get(info.ControlAddress + "/bots")
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if _, err := s.Exec(t.Context(), info.Name, "say only-"+info.Name); err != nil {
			t.Fatal(err)
		}
	}
	for _, info := range infos {
		log := waitForText(t, info.Logs.BDS, "say only-"+info.Name, 10*time.Second)
		if n := strings.Count(log, "say only-"); n != 1 {
			t.Errorf("%s received another environment's command:\n%s", info.Name, log)
		}
	}

	// Taking one down leaves the others alone.
	if err := s.Down(t.Context(), "b", false); err != nil {
		t.Fatal(err)
	}
	requireGone(t, infos[1])
	left, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if !portServed(infos[0].Ports.Control) {
		t.Fatal("portServed misses a port in use")
	}
	if len(left) != 3 {
		t.Fatalf("want 3 environments, got %+v", left)
	}
	for _, info := range left {
		if info.Name == "b" || info.Status != StatusRunning || !info.BotRunning || info.PIDs.BDS == 0 {
			t.Errorf("unexpected survivor %+v", info)
		}
	}
	for _, i := range []int{0, 2, 3} {
		if err := s.Down(t.Context(), names[i], false); err != nil {
			t.Fatal(err)
		}
		requireGone(t, infos[i])
	}
	if left, err := s.List(); err != nil || len(left) != 0 {
		t.Fatalf("want nothing left, got %+v, %v", left, err)
	}
}

func TestUpFailuresLeaveNothingBehind(t *testing.T) {
	s := newSandbox(t)
	var failures []error
	for name, tc := range map[string]struct {
		change func(*UpOptions)
		want   string
	}{
		"server-crash": {func(o *UpOptions) { o.Properties = []Property{{"fake-crash", "true"}} }, "fake crash"},
		"bot-exit":     {func(o *UpOptions) { o.Bot = "Broken" }, "bot cannot join"},
		"no-pack":      {func(o *UpOptions) { o.Packs = []string{"does-not-exist"} }, "does-not-exist"},
		"bad/name":     {nil, "invalid environment name"},
		"port-owned":   {func(o *UpOptions) { o.Properties = []Property{{"server-port", "1"}} }, "managed by the environment"},
	} {
		if tc.change == nil {
			tc.change = func(*UpOptions) {}
		}
		_, err := s.up(name, tc.change)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want an error with %q, got %v", name, tc.want, err)
		}
		failures = append(failures, err)
	}
	if infos, err := s.List(); err != nil || len(infos) != 0 {
		t.Fatalf("failed environments are still there: %+v, %v\nup said: %v", infos, err, errors.Join(failures...))
	}
	if entries, err := os.ReadDir(s.envsDir()); err != nil || len(entries) != 0 {
		t.Fatalf("failed environments left folders: %v, %v", entries, err)
	}
}

func TestBotWaitsForTheServerPort(t *testing.T) {
	s := newSandbox(t)
	port := func(value string) func(*UpOptions) {
		return func(o *UpOptions) { o.Properties = []Property{{"fake-port", value}} }
	}
	s.mustUp(t, "late", port("late"))

	_, err := s.up("closed", port("closed"))
	if err == nil {
		t.Fatal("the environment came up without a server port")
	}
	if !strings.Contains(err.Error(), "not of a pack") {
		t.Errorf("the error does not say whose fault it is: %v", err)
	}
	if strings.Contains(err.Error(), "bot.log") {
		t.Errorf("the bot was sent to a closed port: %v", err)
	}
}

func TestNameIsTakenUntilDown(t *testing.T) {
	s := newSandbox(t)
	first := s.mustUp(t, "same")
	if _, err := s.up("same"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("second up: %v", err)
	}
	if infos, _ := s.List(); len(infos) != 1 || infos[0].PIDs != first.PIDs {
		t.Fatalf("the refused up changed the first environment: %+v", infos)
	}
	if err := s.Down(t.Context(), "same", true); err != nil {
		t.Fatal(err)
	}
	infos, err := s.List()
	if err != nil || len(infos) != 1 || infos[0].Status != StatusStopped || infos[0].PIDs != (PIDs{}) {
		t.Fatalf("kept environment: %+v, %v", infos, err)
	}
	if !strings.Contains(waitForText(t, first.Logs.BDS, "Server started", 0), "Quit correctly") {
		t.Error("the server was not shut down cleanly")
	}
	if err := s.Down(t.Context(), "same", false); err != nil {
		t.Fatal(err)
	}
	requireGone(t, first)
	if err := s.Down(t.Context(), "same", false); err == nil {
		t.Error("down of a missing environment succeeded")
	}
}

// A killed supervisor cannot clean up, so its children must not outlive it.
func TestKilledSupervisorTakesItsChildrenAlong(t *testing.T) {
	s := newSandbox(t)
	info := s.mustUp(t, "killed")
	p, err := os.FindProcess(info.PIDs.Supervisor)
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
		if infos[0].PIDs == (PIDs{}) && infos[0].Status == StatusStopped {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("still running: %+v", infos[0])
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := s.Down(t.Context(), "killed", false); err != nil {
		t.Fatal(err)
	}
	requireGone(t, info)
}

// A recorded id may belong to somebody else by the time `down` runs.
func TestDownSparesAReusedProcessID(t *testing.T) {
	s := newSandbox(t)
	stranger := exec.Command(os.Args[0], "-test.run=^TestHelperSleep$")
	stranger.Env = append(os.Environ(), "GOTESTBDS_TEST_SLEEP=1")
	if err := stranger.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stranger.Process.Kill(); _ = stranger.Wait() }()
	id, err := identify(stranger.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	id.Started--
	dir := s.envDir("old")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	old := &state{Info: Info{Name: "old", Dir: dir, Status: StatusRunning}, Supervisor: id, BDS: id, BotProcess: id}
	if err := writeState(dir, old); err != nil {
		t.Fatal(err)
	}
	if infos, err := s.List(); err != nil || infos[0].Status != StatusStopped {
		t.Fatalf("a stranger counts as the environment: %+v, %v", infos, err)
	}
	if err := s.Down(t.Context(), "old", false); err != nil {
		t.Fatal(err)
	}
	if _, err := startTime(stranger.Process.Pid); err != nil {
		t.Fatal("down stopped a process it did not start")
	}
}

// A process that is already ending may refuse to be killed. Windows says "access
// is denied" then, which is no reason to leave the environment behind.
func TestKillOfAnEndingProcess(t *testing.T) {
	for range 20 {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperSleep$")
		cmd.Env = append(os.Environ(), "GOTESTBDS_TEST_SLEEP=1")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		id, err := identify(cmd.Process.Pid)
		if err != nil {
			t.Fatal(err)
		}
		var kills sync.WaitGroup
		for range 8 {
			kills.Go(func() {
				if err := id.kill(); err != nil {
					t.Error(err)
				}
			})
		}
		kills.Wait()
		_ = cmd.Wait()
	}
}

func TestHelperSleep(*testing.T) {
	if os.Getenv("GOTESTBDS_TEST_SLEEP") != "" {
		time.Sleep(time.Minute)
	}
}

const (
	behaviorManifest = "\xef\xbb\xbf" + `{
  // Minecraft accepts comments here.
  "header": {"uuid": "AAAAAAAA-0000-4000-8000-000000000001", "version": [1, 2, 3]},
  "modules": [{"type": "script"}, {"type": "data"}]
}`
	resourceManifest = `{"header": {"uuid": "aaaaaaaa-0000-4000-8000-000000000002", "version": "1.0.0"}, "modules": [{"type": "resources"}]}`
)

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, content := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(content))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPackSources(t *testing.T) {
	folders := t.TempDir()
	writeTestFile(t, filepath.Join(folders, "bp", "manifest.json"), behaviorManifest)
	writeTestFile(t, filepath.Join(folders, "bp", "scripts", "main.js"), "bp")
	writeTestFile(t, filepath.Join(folders, "bp", "node_modules", "x", "index.js"), "no")
	writeTestFile(t, filepath.Join(folders, "rp", "manifest.json"), resourceManifest)
	addon := filepath.Join(t.TempDir(), "addon.mcaddon")
	writeTestFile(t, addon, string(zipOf(t, map[string]string{
		"bp/manifest.json":   behaviorManifest,
		"bp/scripts/main.js": "bp",
		"rp.mcpack":          string(zipOf(t, map[string]string{"manifest.json": resourceManifest})),
	})))

	for _, source := range []string{folders, addon} {
		staging, world := t.TempDir(), t.TempDir()
		packs, err := stagePacks([]string{source}, staging)
		if err != nil {
			t.Fatalf("%s: %v", source, err)
		}
		if err := installPacks(packs, staging, world); err != nil {
			t.Fatal(err)
		}
		bp := filepath.Join(world, "behavior_packs", "aaaaaaaa-0000-4000-8000-000000000001")
		if raw, err := os.ReadFile(filepath.Join(bp, "scripts", "main.js")); err != nil || string(raw) != "bp" {
			t.Errorf("%s: script not installed: %v", source, err)
		}
		if _, err := os.Stat(filepath.Join(bp, "node_modules")); err == nil {
			t.Error("node_modules was copied into the world")
		}
		for file, want := range map[string]string{
			"world_behavior_packs.json": `[{"pack_id":"aaaaaaaa-0000-4000-8000-000000000001","version":[1,2,3]}]`,
			"world_resource_packs.json": `[{"pack_id":"aaaaaaaa-0000-4000-8000-000000000002","version":"1.0.0"}]`,
		} {
			raw, err := os.ReadFile(filepath.Join(world, file))
			if err != nil {
				t.Fatal(err)
			}
			var got bytes.Buffer
			if err := json.Compact(&got, raw); err != nil || got.String() != want {
				t.Errorf("%s: %s: got %s", source, file, got.String())
			}
		}
	}

	if _, err := stagePacks([]string{folders, addon}, t.TempDir()); err == nil {
		t.Error("the same pack twice was accepted")
	}
	if _, err := stagePacks([]string{t.TempDir()}, t.TempDir()); err == nil {
		t.Error("a folder without a manifest was accepted")
	}
}

func TestPackReachesTheServer(t *testing.T) {
	s := newSandbox(t)
	pack := t.TempDir()
	writeTestFile(t, filepath.Join(pack, "manifest.json"), behaviorManifest)
	info := s.mustUp(t, "packs", func(o *UpOptions) { o.Packs = []string{pack} })
	waitForText(t, info.Logs.BDS, `behavior packs [{"pack_id":"aaaaaaaa-0000-4000-8000-000000000001"`, 5*time.Second)
}

func TestSetProperties(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.properties")
	writeTestFile(t, path, "# server-port=1\r\nserver-port=19132\r\nmotd=x\r\n")
	if err := setProperties(path, []Property{{"server-port", "20001"}, {"new", "1"}, {"new", "2"}}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if want := "# server-port=1\nserver-port=20001\nmotd=x\nnew=2\n"; string(raw) != want {
		t.Errorf("got %q, want %q", raw, want)
	}
}

// A server may rewrite its settings, which must not reach the shared copy.
func TestCloneSharesOnlyReadOnlyFiles(t *testing.T) {
	if bdsBinary == "" {
		t.Skip("no Bedrock Dedicated Server for " + runtime.GOOS)
	}
	src, dst := t.TempDir(), filepath.Join(t.TempDir(), "bds")
	files := []string{bdsBinary, "server.properties", "config/default/permissions.json", "behavior_packs/vanilla/manifest.json"}
	for _, name := range files {
		writeTestFile(t, filepath.Join(src, name), name)
	}
	writeTestFile(t, filepath.Join(src, "worlds", "old", "level.dat"), "x")
	if err := cloneBDS(src, dst, true); err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		a, errA := os.Stat(filepath.Join(src, name))
		b, errB := os.Stat(filepath.Join(dst, name))
		if errA != nil || errB != nil {
			t.Fatal(errA, errB)
		}
		mutable := name == "server.properties" || strings.HasPrefix(name, "config/")
		if mutable && os.SameFile(a, b) {
			t.Errorf("%s is shared", name)
		}
	}
	if _, err := os.Stat(filepath.Join(dst, "worlds")); err == nil {
		t.Error("a world was copied into the new environment")
	}
}

func TestCommandLine(t *testing.T) {
	var out, errOut bytes.Buffer
	root := t.TempDir()
	if code := Main([]string{"list", "--root", root}, &out, &errOut); code != 0 || strings.TrimSpace(out.String()) != "[]" {
		t.Errorf("list: %d %q %q", code, out.String(), errOut.String())
	}
	for _, args := range [][]string{{}, {"nope"}, {"up", "--root", root}, {"up", "--name", "x", "stray"}, {"exec", "--root", root, "--name", "x"}, {"down", "--root", root, "--name", "x"}} {
		out.Reset()
		errOut.Reset()
		if code := Main(args, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), `"error"`) || out.Len() != 0 {
			t.Errorf("%q: %d %q %q", args, code, out.String(), errOut.String())
		}
	}
}
