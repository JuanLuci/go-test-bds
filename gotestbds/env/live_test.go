package env

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestLiveFourEnvironments runs four real servers at the same time through the
// built binary, each with its own world, bot and copy of the E2E pack. Every
// verdict comes from a server log. It downloads BDS, so it only runs when
// GOTESTBDS_LIVE_BINARY names the binary and GOTESTBDS_LIVE_PACK the pack.
// GOTESTBDS_LIVE_LOGS keeps the logs.
func TestLiveFourEnvironments(t *testing.T) {
	binary, pack := os.Getenv("GOTESTBDS_LIVE_BINARY"), os.Getenv("GOTESTBDS_LIVE_PACK")
	if binary == "" || pack == "" {
		t.Skip("set GOTESTBDS_LIVE_BINARY and GOTESTBDS_LIVE_PACK to run against a real BDS")
	}
	root := t.TempDir()
	cli := commandLine(binary, root)
	mustCLI := func(result any, args ...string) {
		t.Helper()
		if err := cli(result, args...); err != nil {
			t.Fatalf("env %q: %v", args, err)
		}
	}

	names := []string{"agent-1", "agent-2", "agent-3", "agent-4"}
	infos := make([]Info, len(names))
	errs := make([]error, len(names))
	t.Cleanup(func() {
		keepLogs(t, infos)
		var left []Info
		if err := cli(&left, "list"); err != nil {
			t.Error(err)
		}
		for _, info := range left {
			if err := cli(nil, "down", "--name", info.Name); err != nil {
				t.Error(err)
			}
		}
	})
	started := time.Now()
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() { errs[i] = cli(&infos[i], "up", "--name", name, "--pack", pack) })
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("%s: %v", names[i], err)
		}
	}
	if t.Failed() {
		return
	}
	t.Logf("four environments up after %s, download included", time.Since(started).Round(time.Second))
	requireSeparate(t, infos)
	requireLocal(t, infos)

	var listed []Info
	mustCLI(&listed, "list")
	if len(listed) != len(names) {
		t.Fatalf("list shows %d environments", len(listed))
	}
	for _, info := range listed {
		if info.Status != StatusRunning || !info.BotRunning {
			t.Errorf("not running: %+v", info)
		}
	}

	// Each world gets its own scoreboard objective, then every server is asked
	// which ones its world has.
	for _, name := range names {
		mustCLI(nil, "exec", "--name", name, "scoreboard objectives add only_"+name+" dummy")
	}
	for _, name := range names {
		mustCLI(nil, "exec", "--name", name, "scoreboard objectives list")
	}
	listedObjective := regexp.MustCompile(`- (only_agent-\d)`)
	for i, info := range infos {
		log := waitForText(t, info.Logs.BDS, "- only_"+names[i], 30*time.Second)
		for _, match := range listedObjective.FindAllStringSubmatch(log, -1) {
			if match[1] != "only_"+names[i] {
				t.Errorf("%s: its world has %s", names[i], match[1])
			}
		}
	}

	// All four run the SDK suite together. The run id proves which run the
	// server is reporting.
	for _, name := range names {
		mustCLI(nil, "exec", "--name", name, `scriptevent gotestbds:run {"runId":"`+name+`","bots":1}`)
	}
	for i, info := range infos {
		log := waitForText(t, info.Logs.BDS, "GOTESTBDS_E2E_RESULT:", 4*time.Minute)
		if !strings.Contains(log, "GOTESTBDS_E2E_RESULT: PASS") {
			t.Errorf("%s: the suite failed", names[i])
		}
		if !strings.Contains(log, "run "+names[i]+" complete") {
			t.Errorf("%s: its log reports another run", names[i])
		}
	}

	// One goes, three stay and still answer.
	mustCLI(nil, "down", "--name", names[0])
	requireGone(t, infos[0])
	for i := 1; i < len(names); i++ {
		mustCLI(nil, "exec", "--name", names[i], "scoreboard objectives add after_down dummy")
		mustCLI(nil, "exec", "--name", names[i], "scoreboard objectives list")
		waitForText(t, infos[i].Logs.BDS, "- after_down", 30*time.Second)
	}
	keepLogs(t, infos[1:])
	for i := 1; i < len(names); i++ {
		mustCLI(nil, "down", "--name", names[i])
		requireGone(t, infos[i])
	}
	mustCLI(&listed, "list")
	if len(listed) != 0 {
		t.Errorf("still listed: %+v", listed)
	}
}

// commandLine returns a function that runs `gotestbds env` the way an agent
// would, against one root, and decodes what it prints.
func commandLine(binary, root string) func(result any, args ...string) error {
	return func(result any, args ...string) error {
		cmd := exec.Command(binary, append([]string{"env", args[0], "--root", root}, args[1:]...)...)
		out, err := cmd.Output()
		if err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				err = errors.New(strings.ReplaceAll(string(exit.Stderr), `\n`, "\n"))
			}
			return err
		}
		if result == nil {
			return nil
		}
		return json.Unmarshal(out, result)
	}
}

// keepLogs copies what is left of the logs out of the environments, and prints
// the end of each server log when the test has failed.
func keepLogs(t *testing.T, infos []Info) {
	for _, info := range infos {
		if info.Dir == "" {
			continue
		}
		if _, err := os.Stat(info.Logs.BDS); err != nil {
			continue
		}
		if t.Failed() {
			t.Logf("%s:%s", info.Name, logTail(info.Logs))
		}
		if target := os.Getenv("GOTESTBDS_LIVE_LOGS"); target != "" {
			if err := copyTree(os.DirFS(filepath.Dir(info.Logs.BDS)), ".", filepath.Join(target, info.Name), nil); err != nil {
				t.Log(err)
			}
		}
	}
}

// requireLocal checks that no server can be joined from another machine: the
// port that starts a join must be closed on every address but the loopback.
func requireLocal(t *testing.T, infos []Info) {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, addr := range addrs {
		ip, ok := addr.(*net.IPNet)
		if !ok || ip.IP.IsLoopback() || ip.IP.To4() == nil {
			continue
		}
		for _, info := range infos {
			target := net.JoinHostPort(ip.IP.String(), strconv.Itoa(info.Ports.Server))
			if conn, err := net.DialTimeout("tcp4", target, 2*time.Second); err == nil {
				_ = conn.Close()
				t.Errorf("%s: reachable from the network at %s", info.Name, target)
			}
		}
	}
}
